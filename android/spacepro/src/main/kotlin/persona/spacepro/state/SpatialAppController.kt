package persona.spacepro.state

import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.Endpoint
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionEvent
import persona.core.contracts.InteractionResolvedEvent
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.Machine
import persona.core.contracts.MachinesEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionsEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.TerminalSize
import persona.core.demo.DemoHub
import persona.core.demo.fromAssets
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerContext
import persona.core.domain.answer.AnswerDraft
import persona.core.hub.HttpMessageTransport
import persona.core.hub.HubChatTransport
import persona.core.hub.HubConnectionConfig
import persona.core.hub.HubNetwork
import persona.core.hub.HubPairingClient
import persona.core.hub.HubTerminalTransport
import persona.core.hub.OkHttpHubConnection
import persona.core.terminal.ScrollbackGrid
import persona.core.terminal.TerminalText
import persona.spacepro.BuildConfig
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.pairing.QrPairingScanActivity
import persona.spacepro.remote.RfbProtocol
import java.util.UUID

/**
 * Single state holder coordinating Persona's native PICO Space Pro multi-window cockpit.
 * Reuses Persona's real `:core:contracts`, `:core:domain`, `:core:hub`, `:core:demo`, and `:core:terminal`.
 */
class SpatialAppController(
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO),
) {
    private val _state = MutableStateFlow(SpatialUiState())
    val state: StateFlow<SpatialUiState> = _state.asStateFlow()

    private var activeDemoHub: DemoHub? = null
    private var activeLiveConnection: OkHttpHubConnection? = null
    private var activeChatTransport: ChatTransport? = null
    private var activeMessageTransport: MessageTransport? = null
    private var activeTerminalTransport: HubTerminalTransport? = null
    private var activeHubScope: HubScope? = null
    private var activeHubUrl: String? = null
    private var activeToken: String? = null
    private var activeFingerprint: String? = null
    private var activeSystemOrigins: Set<String> = emptySet()
    private var hubJob: Job? = null
    private var hubCoroutineScope: CoroutineScope? = null
    private var pairingJob: Job? = null
    private var eventCollectorJob: Job? = null
    private var noticeCollectorJob: Job? = null
    private var connectionStateJob: Job? = null
    private val terminalGridsLock = Any()
    private val hubStorageLock = Any()
    // Monotonic hub-lifecycle generation guarded by hubStorageLock (lock order: hubStorageLock -> terminalGridsLock).
    private var lifecycleGen: Long = 0L
    private val terminalGrids = mutableMapOf<SessionKey, ScrollbackGrid>()
    private val subscribedSessions = mutableSetOf<SessionKey>()
    private val activeTerminalSessions = mutableSetOf<SessionKey>()
    private val detachedAgentWindows = mutableSetOf<SessionKey>()
    private val retryOpIds = mutableMapOf<SessionKey, Pair<String, String>>()

    fun bootstrap(context: Context) {
        val savedLang = SpatialLocale.loadSavedSelection(context)
        _state.update { it.copy(selectedLanguageTag = savedLang) }
        restoreSavedHubIfPresent(context)
    }

    fun selectPrimaryDestination(destination: PrimaryDestination) {
        _state.update { it.copy(primaryDestination = destination, settingsOpen = false) }
    }

    fun openSettings(section: SettingsSection = SettingsSection.Connection) {
        _state.update { it.copy(settingsOpen = true, settingsSection = section) }
    }

    fun closeSettings() {
        _state.update { it.copy(settingsOpen = false) }
    }

    fun selectSettingsSection(section: SettingsSection) {
        _state.update { it.copy(settingsSection = section) }
    }

    fun openManualPairingSettings() {
        _state.update { it.copy(settingsOpen = true, settingsSection = SettingsSection.Connection) }
    }

    fun updatePairingLinkInput(value: String) {
        _state.update { it.copy(pairingLinkInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun updatePairingTokenInput(value: String) {
        _state.update { it.copy(pairingTokenInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun setLanguageSelection(context: Context, tag: String) {
        SpatialLocale.saveSelection(context, tag)
        _state.update { it.copy(selectedLanguageTag = tag) }
        if (_state.value.workspaceMode == WorkspaceMode.Demo) {
            enterDemo(SpatialLocale.wrapContext(context, tag))
        }
    }

    fun dismissBannerNotice() {
        _state.update { it.copy(bannerNotice = null) }
    }

    fun selectAssistantSession(sessionKey: SessionKey) {
        val delta = synchronized(hubStorageLock) {
            val previous = _state.value.selectedAssistantSessionKey
            _state.update { it.copy(selectedAssistantSessionKey = sessionKey, settingsOpen = false) }
            buildCleanupDeltaLocked(
                candidateKeys = if (previous != null && previous != sessionKey) listOf(previous) else emptyList(),
                subscribeKey = sessionKey,
            )
        }
        dispatchWireDelta(delta)
        loadSessionItems(sessionKey)
    }

    fun selectMachineFilter(machineId: String?) {
        _state.update { it.copy(selectedMachineFilterId = machineId) }
    }

    fun selectAgentFilter(filter: AgentQuickFilter) {
        _state.update { it.copy(agentFilter = filter) }
    }

    fun updateDraft(sessionKey: SessionKey, draft: String) {
        _state.update { current ->
            current.copy(drafts = current.drafts + (sessionKey to draft))
        }
    }

    fun toggleToolGroupExpanded(groupId: String) {
        _state.update { current ->
            val updated = if (groupId in current.expandedToolGroups) {
                current.expandedToolGroups - groupId
            } else {
                current.expandedToolGroups + groupId
            }
            current.copy(expandedToolGroups = updated)
        }
    }

    fun markPlanReviewed(interactionId: String) {
        _state.update { it.copy(reviewedPlanIds = it.reviewedPlanIds + interactionId) }
    }

    private fun subwindowSessionKey(state: SpatialUiState): SessionKey? = when (val mode = state.subwindowMode) {
        is SubwindowMode.AgentInspector -> mode.sessionKey
        is SubwindowMode.NeedsYouReviewer -> mode.interactionId?.let { id ->
            state.pendingInteractions.firstOrNull { it.id == id }?.sessionKey
        }
        SubwindowMode.None, SubwindowMode.PicoHooks -> null
    }

    fun openAgentInSubwindow(sessionKey: SessionKey, tab: SubwindowTab = SubwindowTab.Terminal) {
        val delta = synchronized(hubStorageLock) {
            val previous = subwindowSessionKey(_state.value)
            _state.update {
                it.copy(
                    selectedAgentSessionKey = sessionKey,
                    subwindowMode = SubwindowMode.AgentInspector(sessionKey, tab),
                )
            }
            buildCleanupDeltaLocked(
                candidateKeys = if (previous != null && previous != sessionKey) listOf(previous) else emptyList(),
                subscribeKey = sessionKey,
            )
        }
        dispatchWireDelta(delta)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
    }

    fun switchSubwindowTab(tab: SubwindowTab) {
        _state.update { current ->
            val mode = current.subwindowMode as? SubwindowMode.AgentInspector ?: return@update current
            current.copy(subwindowMode = mode.copy(tab = tab))
        }
    }

    fun closeSubwindow() {
        val delta = synchronized(hubStorageLock) {
            val closingKey = subwindowSessionKey(_state.value)
            _state.update { it.copy(subwindowMode = SubwindowMode.None) }
            buildCleanupDeltaLocked(listOfNotNull(closingKey))
        }
        dispatchWireDelta(delta)
    }

    fun openPicoHooksSubwindow() {
        val delta = synchronized(hubStorageLock) {
            val closingKey = subwindowSessionKey(_state.value)
            _state.update { it.copy(subwindowMode = SubwindowMode.PicoHooks) }
            buildCleanupDeltaLocked(listOfNotNull(closingKey))
        }
        dispatchWireDelta(delta)
    }

    /** Matches visionOS Needs You behavior: jumps to oldest pending interaction, or cycles to the next one. */
    fun reviewNextNeedsYou() {
        var nextKeyToLoad: SessionKey? = null
        val delta = synchronized(hubStorageLock) {
            val closingKey = subwindowSessionKey(_state.value)
            val pending = _state.value.actionableInteractions
            if (pending.isEmpty()) {
                _state.update { it.copy(subwindowMode = SubwindowMode.NeedsYouReviewer(null)) }
                buildCleanupDeltaLocked(listOfNotNull(closingKey))
            } else {
                val currentId = (_state.value.subwindowMode as? SubwindowMode.NeedsYouReviewer)?.interactionId
                val currentIdx = pending.indexOfFirst { it.id == currentId }
                val next = if (currentIdx >= 0 && pending.size > 1) {
                    pending[(currentIdx + 1) % pending.size]
                } else {
                    pending.first()
                }
                _state.update {
                    it.copy(
                        selectedAgentSessionKey = next.sessionKey,
                        subwindowMode = SubwindowMode.NeedsYouReviewer(next.id),
                    )
                }
                nextKeyToLoad = next.sessionKey
                // buildCleanupDeltaLocked drops unused terminal streams even when closingKey == next.sessionKey.
                buildCleanupDeltaLocked(
                    candidateKeys = listOfNotNull(closingKey),
                    subscribeKey = next.sessionKey,
                )
            }
        }
        dispatchWireDelta(delta)
        nextKeyToLoad?.let(::loadSessionItems)
    }

    fun popOutAgentWindow(context: Context, sessionKey: SessionKey) {
        val delta = synchronized(hubStorageLock) {
            _state.update {
                it.copy(
                    selectedAgentSessionKey = sessionKey,
                    poppedAgentWindowKey = sessionKey,
                )
            }
            buildCleanupDeltaLocked(emptyList(), subscribeKey = sessionKey)
        }
        dispatchWireDelta(delta)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
        PicoOsHooks.openDetachedAgentWindow(context, sessionKey.machineId, sessionKey.sessionId)
    }

    fun attachDetachedAgentWindow(sessionKey: SessionKey) {
        val delta = synchronized(hubStorageLock) {
            synchronized(terminalGridsLock) {
                detachedAgentWindows += sessionKey
            }
            buildCleanupDeltaLocked(emptyList(), subscribeKey = sessionKey)
        }
        dispatchWireDelta(delta)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
    }

    fun detachAgentWindow(sessionKey: SessionKey) {
        val delta = synchronized(hubStorageLock) {
            synchronized(terminalGridsLock) {
                detachedAgentWindows -= sessionKey
            }
            buildCleanupDeltaLocked(listOf(sessionKey))
        }
        dispatchWireDelta(delta)
    }

    fun openRemoteScreenWindow(context: Context, machine: Machine) {
        synchronized(hubStorageLock) {
            val currentState = _state.value
            val isDemo = currentState.workspaceMode == WorkspaceMode.Demo
            val existing = currentState.remoteScreenTargets[machine.id]
            val liveUrl = activeLiveConnection?.route?.value?.endpoint?.url ?: activeHubUrl
            val isSystemTrusted = activeFingerprint == null ||
                (liveUrl?.let(RfbProtocol::originKey)?.let { it in activeSystemOrigins } == true)
            val target = RemoteScreenTarget(
                machineId = machine.id,
                machineName = machine.displayName,
                hubUrl = liveUrl,
                bearerToken = activeToken,
                hubFingerprint = activeFingerprint,
                systemTrusted = isSystemTrusted,
                demoMode = isDemo,
                viewOnly = existing?.viewOnly ?: true,
            )
            _state.update { current ->
                current.copy(
                    remoteScreenTargets = current.remoteScreenTargets + (machine.id to target),
                    activeRemoteScreenMachineId = machine.id,
                )
            }
        }
        PicoOsHooks.openDetachedRemoteScreenWindow(context, machine.id)
    }

    fun toggleRemoteScreenViewOnly(machineId: String? = null) {
        _state.update { current ->
            val target = machineId?.let { current.remoteScreenTargets[it] }
                ?: current.remoteScreenTarget
                ?: return@update current
            val updated = target.copy(viewOnly = !target.viewOnly)
            current.copy(remoteScreenTargets = current.remoteScreenTargets + (target.machineId to updated))
        }
    }

    fun toggleVoiceListening() {
        _state.update { it.copy(voiceListening = !it.voiceListening) }
    }

    fun dispatchVoicePrompt(prompt: String) {
        val target = _state.value.activeAssistantSession?.key ?: return
        _state.update { it.copy(voiceListening = false, primaryDestination = PrimaryDestination.Assistant) }
        sendMessage(target, prompt)
    }

    fun enterDemo(context: Context) {
        val demoGen: Long
        val childScope: CoroutineScope
        val previousResources: Pair<DemoHub?, OkHttpHubConnection?>
        synchronized(hubStorageLock) {
            previousResources = teardownActiveHubLocked(cancelPairing = true)
            demoGen = lifecycleGen
            childScope = createHubCoroutineScopeLocked()
        }
        previousResources.first?.close()
        previousResources.second?.close()
        val localizedContext = SpatialLocale.wrapContext(context)
        childScope.launch {
            val demo = DemoHub.fromAssets(localizedContext, childScope)
            val attached = synchronized(hubStorageLock) {
                if (lifecycleGen != demoGen) {
                    false
                } else {
                    activeDemoHub = demo
                    activeChatTransport = demo
                    activeMessageTransport = demo
                    activeHubScope = demo.hubScope
                    activeHubUrl = null
                    activeToken = null
                    activeFingerprint = null
                    activeSystemOrigins = emptySet()
                    true
                }
            }
            if (!attached) {
                demo.close()
                return@launch
            }

            val assistantInfo = runCatching { demo.assistant() }.getOrNull()
            val mainId = (assistantInfo?.get("main") as? JsonPrimitive)?.contentOrNull
            val machines = runCatching { demo.machines() }.getOrDefault(emptyList())
            val sessions = runCatching { demo.sessions() }.getOrDefault(emptyList())
            val interactions = runCatching { demo.interactions() }.getOrDefault(emptyList())
            val initialAssistant = sessions.firstOrNull { it.assistant && it.sessionId == mainId }
                ?: sessions.firstOrNull { it.assistant }
            val initialAgent = sessions.firstOrNull { !it.assistant }
            val initialScreen = machines.firstOrNull()?.let { m ->
                RemoteScreenTarget(
                    machineId = m.id,
                    machineName = m.displayName,
                    demoMode = true,
                    viewOnly = true,
                )
            }

            synchronized(hubStorageLock) {
                if (lifecycleGen != demoGen || activeDemoHub !== demo) return@launch
                _state.update { current ->
                    SpatialUiState(
                        workspaceMode = WorkspaceMode.Demo,
                        primaryDestination = current.primaryDestination,
                        selectedLanguageTag = current.selectedLanguageTag,
                        machines = machines,
                        sessions = sessions,
                        mainAssistantSessionId = mainId,
                        selectedAssistantSessionKey = initialAssistant?.key,
                        selectedAgentSessionKey = initialAgent?.key,
                        pendingInteractions = interactions,
                        remoteScreenTargets = initialScreen?.let { mapOf(it.machineId to it) }.orEmpty(),
                        activeRemoteScreenMachineId = initialScreen?.machineId,
                    )
                }
                attachHubCollectorsLocked(
                    connection = demo,
                    hubGen = demoGen,
                    activeScope = childScope,
                    chatTransport = demo,
                    hubScope = demo.hubScope,
                )
                noticeCollectorJob?.cancel()
                noticeCollectorJob = childScope.launch {
                    demo.notices.collect { note ->
                        synchronized(hubStorageLock) {
                            if (lifecycleGen != demoGen || activeDemoHub !== demo) return@collect
                            _state.update { it.copy(bannerNotice = note) }
                        }
                    }
                }
            }

            initialAssistant?.key?.let { key ->
                loadSessionItemsFor(key, demoGen, demo, demo.hubScope, childScope)
            }
            initialAgent?.key?.let { key ->
                loadSessionItemsFor(key, demoGen, demo, demo.hubScope, childScope)
                ensureTerminalPreview(key)
            }

            if (isCurrentHubGen(demoGen)) {
                demo.reconnect()
            }
        }
    }

    fun exitDemo() {
        val previousResources = synchronized(hubStorageLock) {
            val resources = teardownActiveHubLocked(cancelPairing = true)
            _state.update {
                SpatialUiState(
                    selectedLanguageTag = it.selectedLanguageTag,
                    workspaceMode = WorkspaceMode.Unpaired,
                )
            }
            resources
        }
        previousResources.first?.close()
        previousResources.second?.close()
    }

    fun onQrPairingScanned(context: Context, scannedText: String, confirmedReplace: Boolean = false) {
        val hasExistingHub = synchronized(hubStorageLock) {
            _state.value.workspaceMode is WorkspaceMode.Live ||
                SecureHubStore.hasStoredHub(context) ||
                SecureHubStore.load(context) != null
        }
        if (!confirmedReplace && hasExistingHub) {
            _state.update {
                it.copy(
                    pairingLinkInput = scannedText,
                    pendingPairLinkConfirmation = scannedText,
                    settingsOpen = true,
                    settingsSection = SettingsSection.Connection,
                    pairingStatus = PairingStatus.Idle,
                )
            }
            return
        }
        _state.update { it.copy(pairingLinkInput = scannedText, pendingPairLinkConfirmation = null) }
        pairFromInputs(context, scannedText, "")
    }

    fun confirmPendingPairLink(context: Context) {
        val link = _state.value.pendingPairLinkConfirmation ?: return
        onQrPairingScanned(context, link, confirmedReplace = true)
    }

    fun dismissPendingPairLink() {
        _state.update { it.copy(pendingPairLinkConfirmation = null) }
    }

    fun pairFromInputs(context: Context, rawLink: String = _state.value.pairingLinkInput, manualToken: String = _state.value.pairingTokenInput) {
        val parsed = PairingInputParser.parse(rawLink, manualToken)
        if (parsed == null) {
            _state.update { it.copy(pairingStatus = PairingStatus.Failed("invalid_input")) }
            return
        }
        val job = synchronized(hubStorageLock) {
            pairingJob?.cancel()
            val expectedGen = lifecycleGen
            val launched = scope.launch(start = CoroutineStart.LAZY) {
                val thisJob = coroutineContext[Job]
                synchronized(hubStorageLock) {
                    if (!isActive || pairingJob !== thisJob || lifecycleGen != expectedGen) return@launch
                    _state.update {
                        it.copy(
                            pairingStatus = PairingStatus.Connecting("probe"),
                            pendingPairLinkConfirmation = null,
                        )
                    }
                }
                val addresses = listOf(parsed.url) + parsed.alternates
                var client: HubPairingClient? = null
                try {
                    client = HubPairingClient(
                        expectedHubId = parsed.hubId,
                        fingerprint = parsed.fingerprint,
                        addresses = addresses,
                        version = BuildConfig.VERSION_NAME,
                        systemOrigins = parsed.systemOrigins,
                    )
                    val paired = client.pair(
                        token = parsed.token,
                        deviceName = "PICO Space Pro",
                    ) { progress ->
                        synchronized(hubStorageLock) {
                            if (isActive && pairingJob === thisJob && lifecycleGen == expectedGen) {
                                _state.update { it.copy(pairingStatus = PairingStatus.Connecting(progress.stage.name)) }
                            }
                        }
                    }
                    // Atomically verify cancellation/lifecycle fence, validate/persist endpoints, and activate the live hub.
                    val activation = synchronized(hubStorageLock) {
                        if (!isActive || pairingJob !== thisJob || lifecycleGen != expectedGen) {
                            return@launch
                        }
                        val allowedUrls = filterAllowedHubUrls(paired.address, paired.candidates)
                        if (allowedUrls.isEmpty()) {
                            _state.update {
                                it.copy(pairingStatus = PairingStatus.Failed("invalid_hub_endpoint"))
                            }
                            return@launch
                        }
                        val primaryAddress = allowedUrls.first()
                        val filteredCandidates = allowedUrls.drop(1)
                        val persisted = persistPairedHub(
                            context = context,
                            hubId = paired.hubId,
                            address = primaryAddress,
                            token = paired.token,
                            fingerprint = paired.fingerprint,
                            deviceId = paired.deviceId,
                            candidates = filteredCandidates,
                            systemOrigins = paired.systemOrigins,
                        )
                        if (!persisted) {
                            _state.update {
                                it.copy(pairingStatus = PairingStatus.Failed("secure_storage_unavailable"))
                            }
                            return@launch
                        }
                        pairingJob = null
                        connectLiveHubLocked(
                            hubId = paired.hubId,
                            address = primaryAddress,
                            token = paired.token,
                            fingerprint = paired.fingerprint,
                            deviceId = paired.deviceId,
                            candidates = filteredCandidates,
                            systemOrigins = paired.systemOrigins,
                        ) ?: return@launch
                    }
                    activation.previousResources.first?.close()
                    activation.previousResources.second?.close()
                    if (isCurrentLiveConnection(activation.generation, activation.connection)) {
                        activation.connection.reconnect()
                    }
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    synchronized(hubStorageLock) {
                        if (isActive && pairingJob === thisJob && lifecycleGen == expectedGen) {
                            _state.update {
                                it.copy(pairingStatus = PairingStatus.Failed(error.message ?: error.javaClass.simpleName))
                            }
                        }
                    }
                } finally {
                    client?.close()
                    synchronized(hubStorageLock) {
                        if (pairingJob === thisJob) {
                            pairingJob = null
                        }
                    }
                }
            }
            pairingJob = launched
            launched
        }
        job.start()
    }

    fun disconnectHub(context: Context) {
        val previousResources = synchronized(hubStorageLock) {
            clearPersistedHub(context)
            val resources = teardownActiveHubLocked(cancelPairing = true)
            _state.update {
                SpatialUiState(
                    selectedLanguageTag = it.selectedLanguageTag,
                    workspaceMode = WorkspaceMode.Unpaired,
                )
            }
            resources
        }
        previousResources.first?.close()
        previousResources.second?.close()
    }

    fun sendMessage(sessionKey: SessionKey, rawText: String) {
        val text = rawText.trim()
        if (text.isEmpty()) return
        val hubGen: Long
        val transport: MessageTransport
        val chatTransport: ChatTransport?
        val hubScope: HubScope
        val activeScope: CoroutineScope
        val clientMsgId: String
        synchronized(hubStorageLock) {
            transport = activeMessageTransport ?: return
            hubScope = activeHubScope ?: return
            chatTransport = activeChatTransport
            activeScope = hubCoroutineScope ?: scope
            hubGen = lifecycleGen
            // Reuse the same opId/clientMessageId when retrying an identical restored draft after NoReceipt.
            clientMsgId = synchronized(terminalGridsLock) {
                val saved = retryOpIds[sessionKey]
                if (saved != null && saved.first == text) {
                    saved.second
                } else {
                    UUID.randomUUID().toString()
                }
            }
            val optimistic = OptimisticMessage(
                clientMessageId = clientMsgId,
                text = text,
                status = OptimisticStatus.Processing,
            )
            // Super Rule 5: immediate local feedback ("Processing") before network scheduling or model output.
            _state.update { current ->
                val prevList = current.optimisticMessages[sessionKey].orEmpty()
                    .filterNot { it.clientMessageId == clientMsgId }
                current.copy(
                    drafts = current.drafts + (sessionKey to ""),
                    optimisticMessages = current.optimisticMessages + (sessionKey to (prevList + optimistic)),
                )
            }
        }

        activeScope.launch {
            val result = runCatching {
                transport.send(
                    MessageRequest(
                        scope = hubScope,
                        session = sessionKey,
                        text = text,
                        clientMessageId = clientMsgId,
                        opId = clientMsgId,
                    ),
                )
            }.getOrElse { err ->
                MessageTransportResult.HubError(error = err.message, retryable = true)
            }
            var shouldReload = false
            synchronized(hubStorageLock) {
                if (lifecycleGen != hubGen || activeHubScope !== hubScope) return@launch
                when (result) {
                    MessageTransportResult.Accepted, MessageTransportResult.Kept -> {
                        synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                        _state.update { current ->
                            val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                                if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Delivered) else it
                            }
                            current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                        }
                        shouldReload = true
                    }
                    MessageTransportResult.Held -> {
                        synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                        _state.update { current ->
                            val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                                if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Held) else it
                            }
                            current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                        }
                        shouldReload = true
                    }
                    MessageTransportResult.NoReceipt, MessageTransportResult.NotSent -> {
                        // Preserve retryOpIds on both NoReceipt and offline NotSent so retries stay idempotent.
                        synchronized(terminalGridsLock) { retryOpIds[sessionKey] = text to clientMsgId }
                        val code = if (result == MessageTransportResult.NoReceipt) "no_receipt" else "not_sent"
                        _state.update { current ->
                            val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                                if (it.clientMessageId == clientMsgId) {
                                    it.copy(status = OptimisticStatus.Failed, error = code)
                                } else it
                            }
                            val restoredDraft = current.drafts[sessionKey].orEmpty().ifEmpty { text }
                            current.copy(
                                drafts = current.drafts + (sessionKey to restoredDraft),
                                optimisticMessages = current.optimisticMessages + (sessionKey to updated),
                            )
                        }
                    }
                    else -> {
                        synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                        val reason = (result as? MessageTransportResult.HubError)?.error
                        _state.update { current ->
                            val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                                if (it.clientMessageId == clientMsgId) {
                                    it.copy(status = OptimisticStatus.Failed, error = reason)
                                } else it
                            }
                            val restoredDraft = current.drafts[sessionKey].orEmpty().ifEmpty { text }
                            current.copy(
                                drafts = current.drafts + (sessionKey to restoredDraft),
                                optimisticMessages = current.optimisticMessages + (sessionKey to updated),
                            )
                        }
                    }
                }
            }
            if (shouldReload && chatTransport != null) {
                loadSessionItemsFor(sessionKey, hubGen, chatTransport, hubScope, activeScope)
            }
        }
    }

    fun resolveInteraction(
        interaction: Interaction,
        action: AnswerAction,
        draft: AnswerDraft = AnswerDraft(),
    ) {
        val hubGen: Long
        val transport: ChatTransport
        val hubScope: HubScope
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            transport = activeChatTransport ?: return
            hubScope = activeHubScope ?: return
            activeScope = hubCoroutineScope ?: scope
            hubGen = lifecycleGen
        }
        val hasReviewedNonBlankPlan = !interaction.plan.isNullOrBlank() && interaction.id in _state.value.reviewedPlanIds
        val context = AnswerContext(
            fullPlanRead = interaction.kind != "plan" || hasReviewedNonBlankPlan,
        )
        val built = AnswerBuilder.build(interaction, action, draft, context)
        val resolution = built.resolution ?: return
        activeScope.launch {
            runCatching {
                transport.resolveOccurrence(interaction, resolution)
            }.onSuccess {
                handleInteractionRemoved(
                    interactionId = interaction.id,
                    fallbackSessionKey = interaction.sessionKey,
                    expectedHubGen = hubGen,
                    expectedHubScope = hubScope,
                    chatTransport = transport,
                    childScope = activeScope,
                    reloadResolvedSession = true,
                )
            }.onFailure { err ->
                synchronized(hubStorageLock) {
                    if (lifecycleGen != hubGen || activeHubScope !== hubScope) return@onFailure
                    _state.update { it.copy(bannerNotice = err.message ?: err.javaClass.simpleName) }
                }
            }
        }
    }

    fun sendTerminalKeys(sessionKey: SessionKey, keys: List<String>, text: String = "") {
        val hubGen: Long
        val liveTerminal: HubTerminalTransport?
        val hubScope: HubScope?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            liveTerminal = activeTerminalTransport
            hubScope = activeHubScope
            activeScope = hubCoroutineScope ?: scope
            hubGen = lifecycleGen
        }
        if (liveTerminal != null) {
            activeScope.launch {
                val failed = runCatching { liveTerminal.keys(sessionKey, keys, text) }.exceptionOrNull()
                if (failed != null) {
                    synchronized(hubStorageLock) {
                        if (lifecycleGen == hubGen && activeHubScope === hubScope) {
                            _state.update { it.copy(bannerNotice = failed.message ?: failed.javaClass.simpleName) }
                        }
                    }
                }
            }
            return
        }
        // Interactive local VT grid update in Demo Mode using herdr/orca canonical lowercase key names.
        val rendered = buildString {
            if (text.isNotEmpty()) append("\r\n$ ").append(text)
            if ("enter" in keys || text.endsWith("\n")) append("\r\n[demo] command queued on workstation\r\n$ ")
            if ("ctrl+c" in keys) append("^C\r\n$ ")
        }
        if (rendered.isNotEmpty()) {
            val snapshot = synchronized(terminalGridsLock) {
                val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                grid.apply(full = false, cols = 88, rows = 26, bytes = rendered.toByteArray(), keep = true)
                buildTerminalSnapshotLocked(grid, isLive = false)
            }
            publishTerminalSnapshot(sessionKey, snapshot)
        }
    }

    fun handleIncomingCommand(context: Context, command: PicoOsHooks.ResolvedIntentCommand) {
        when (command) {
            PicoOsHooks.ResolvedIntentCommand.OpenAssistant -> selectPrimaryDestination(PrimaryDestination.Assistant)
            PicoOsHooks.ResolvedIntentCommand.OpenAgents -> selectPrimaryDestination(PrimaryDestination.Agents)
            PicoOsHooks.ResolvedIntentCommand.ReviewNeedsYou -> reviewNextNeedsYou()
            PicoOsHooks.ResolvedIntentCommand.StartQrPairing -> QrPairingScanActivity.launch(context)
            PicoOsHooks.ResolvedIntentCommand.EnterDemo -> enterDemo(context)
            is PicoOsHooks.ResolvedIntentCommand.PairLink -> onQrPairingScanned(context, command.link)
            is PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow -> {
                val target = if (!command.machineId.isNullOrBlank() && !command.sessionId.isNullOrBlank()) {
                    SessionKey(command.machineId, command.sessionId)
                } else {
                    _state.value.agentSessions.firstOrNull()?.key
                }
                if (target != null) popOutAgentWindow(context, target)
            }
            is PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen -> {
                val requestedId = command.machineId?.trim()?.takeIf(String::isNotEmpty)
                val machine = if (requestedId != null) {
                    // Never fall back to opening a different machine when an explicit machineId is unknown.
                    _state.value.machines.firstOrNull { it.id == requestedId }
                } else {
                    _state.value.machines.firstOrNull { it.online }
                        ?: _state.value.machines.firstOrNull()
                }
                if (machine != null) openRemoteScreenWindow(context, machine)
            }
        }
    }

    private fun isCurrentHubGen(hubGen: Long): Boolean = synchronized(hubStorageLock) {
        lifecycleGen == hubGen
    }

    private fun isCurrentLiveConnection(hubGen: Long, connection: OkHttpHubConnection): Boolean = synchronized(hubStorageLock) {
        lifecycleGen == hubGen && activeLiveConnection === connection
    }

    fun loadSessionItems(sessionKey: SessionKey) {
        val hubGen: Long
        val transport: ChatTransport
        val hubScope: HubScope
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            transport = activeChatTransport ?: return
            hubScope = activeHubScope ?: return
            activeScope = hubCoroutineScope ?: scope
            hubGen = lifecycleGen
        }
        loadSessionItemsFor(
            sessionKey = sessionKey,
            hubGen = hubGen,
            transport = transport,
            hubScope = hubScope,
            activeScope = activeScope,
        )
    }

    private fun loadSessionItemsFor(
        sessionKey: SessionKey,
        hubGen: Long,
        transport: ChatTransport,
        hubScope: HubScope,
        activeScope: CoroutineScope,
    ) {
        activeScope.launch {
            runCatching {
                transport.items(sessionKey, ItemsQuery())
            }.onSuccess { response ->
                synchronized(hubStorageLock) {
                    if (lifecycleGen != hubGen || activeHubScope !== hubScope) return@onSuccess
                    _state.update { current ->
                        val merged = mergeSessionItems(current.itemsBySession[sessionKey].orEmpty(), response.items)
                        current.copy(itemsBySession = current.itemsBySession + (sessionKey to merged))
                    }
                }
            }
        }
    }

    private data class SubscriptionWireDelta(
        val hubGen: Long,
        val connection: OkHttpHubConnection?,
        val terminalTransport: HubTerminalTransport?,
        val subscribeSessions: List<SessionKey> = emptyList(),
        val unsubscribeSessions: List<SessionKey> = emptyList(),
        val unsubscribeTerminals: List<SessionKey> = emptyList(),
    )

    private fun isSessionInUseLocked(state: SpatialUiState, sessionKey: SessionKey): Boolean {
        val usedByAssistant = state.selectedAssistantSessionKey == sessionKey
        val usedByInspector = (state.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val usedByReviewer = subwindowSessionKey(state) == sessionKey
        val usedByDetached = sessionKey in detachedAgentWindows
        return usedByAssistant || usedByInspector || usedByReviewer || usedByDetached
    }

    private fun isTerminalInUseLocked(state: SpatialUiState, sessionKey: SessionKey): Boolean {
        val usedByInspector = (state.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val usedByDetached = sessionKey in detachedAgentWindows
        return usedByInspector || usedByDetached
    }

    private fun buildCleanupDeltaLocked(
        candidateKeys: Collection<SessionKey>,
        subscribeKey: SessionKey? = null,
    ): SubscriptionWireDelta {
        val current = _state.value
        val unsubTerms = mutableListOf<SessionKey>()
        val unsubSess = mutableListOf<SessionKey>()
        val subSess = mutableListOf<SessionKey>()
        synchronized(terminalGridsLock) {
            for (key in candidateKeys.distinct()) {
                if (!isTerminalInUseLocked(current, key) && activeTerminalSessions.remove(key)) {
                    unsubTerms += key
                }
                if (!isSessionInUseLocked(current, key) && subscribedSessions.remove(key)) {
                    unsubSess += key
                }
            }
            if (subscribeKey != null) {
                subscribedSessions += subscribeKey
                subSess += subscribeKey
            }
        }
        return SubscriptionWireDelta(
            hubGen = lifecycleGen,
            connection = activeLiveConnection,
            terminalTransport = activeTerminalTransport,
            subscribeSessions = subSess,
            unsubscribeSessions = unsubSess,
            unsubscribeTerminals = unsubTerms,
        )
    }

    private fun dispatchWireDelta(delta: SubscriptionWireDelta) {
        val terminal = delta.terminalTransport
        if (terminal != null) {
            delta.unsubscribeTerminals.forEach { key ->
                unsubscribeTerminalIfUntracked(terminal, key, delta.hubGen)
            }
        }
        val conn = delta.connection
        if (conn != null) {
            delta.unsubscribeSessions.forEach { key ->
                sendSessionUnsubscribeIfUntracked(conn, key, delta.hubGen)
            }
            delta.subscribeSessions.forEach { key ->
                sendSessionSubscribeIfStillTracked(conn, key, delta.hubGen)
            }
        }
    }

    private fun sendSessionSubscribe(connection: OkHttpHubConnection, sessionKey: SessionKey) {
        val highestSeq = _state.value.itemsBySession[sessionKey]?.maxOfOrNull { it.seq }
        val subscribeMsg = buildJsonObject {
            put("type", "subscribe")
            put("machine_id", sessionKey.machineId)
            put("session_id", sessionKey.sessionId)
            if (highestSeq != null && highestSeq > 0L) {
                put("since_seq", highestSeq)
            }
        }
        connection.send(subscribeMsg)
    }

    private fun sendSessionUnsubscribe(connection: OkHttpHubConnection, sessionKey: SessionKey) {
        connection.send(
            buildJsonObject {
                put("type", "unsubscribe")
                put("machine_id", sessionKey.machineId)
                put("session_id", sessionKey.sessionId)
            },
        )
    }

    private fun sendSessionSubscribeIfStillTracked(
        connection: OkHttpHubConnection,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
    ) {
        val stillTracked = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeLiveConnection !== connection) return
            synchronized(terminalGridsLock) { sessionKey in subscribedSessions }
        }
        if (!stillTracked) return
        sendSessionSubscribe(connection, sessionKey)
        // Re-check after wire send in case close/detach removed sessionKey concurrently with send().
        val removedDuringSend = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeLiveConnection !== connection) return
            synchronized(terminalGridsLock) { sessionKey !in subscribedSessions }
        }
        if (removedDuringSend) {
            sendSessionUnsubscribe(connection, sessionKey)
        }
    }

    private fun sendSessionUnsubscribeIfUntracked(
        connection: OkHttpHubConnection,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
    ) {
        val stillUntracked = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeLiveConnection !== connection) return
            synchronized(terminalGridsLock) { sessionKey !in subscribedSessions }
        }
        if (!stillUntracked) return
        sendSessionUnsubscribe(connection, sessionKey)
        val readdedDuringSend = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeLiveConnection !== connection) return
            synchronized(terminalGridsLock) { sessionKey in subscribedSessions }
        }
        if (readdedDuringSend) {
            sendSessionSubscribe(connection, sessionKey)
        }
    }

    private fun subscribeTerminalIfStillTracked(
        hubGen: Long,
        connection: OkHttpHubConnection?,
        terminalTransport: HubTerminalTransport,
        sessionKey: SessionKey,
    ): Boolean {
        val stillTracked = synchronized(hubStorageLock) {
            val connMatches = connection == null || activeLiveConnection === connection
            lifecycleGen == hubGen &&
                connMatches &&
                activeTerminalTransport === terminalTransport &&
                synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
        }
        if (!stillTracked) return false
        val subscribed = terminalTransport.subscribe(
            key = sessionKey,
            epoch = null,
            after = 0,
            size = TerminalSize(cols = 88, rows = 26),
            takeover = false,
        )
        val removedDuringSend = synchronized(hubStorageLock) {
            val connMatches = connection == null || activeLiveConnection === connection
            lifecycleGen == hubGen &&
                connMatches &&
                activeTerminalTransport === terminalTransport &&
                synchronized(terminalGridsLock) { sessionKey !in activeTerminalSessions }
        }
        if (removedDuringSend) {
            terminalTransport.unsubscribe(sessionKey)
            return false
        }
        return subscribed
    }

    private fun unsubscribeTerminalIfUntracked(
        terminalTransport: HubTerminalTransport,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
    ) {
        val stillUntracked = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeTerminalTransport !== terminalTransport) return
            synchronized(terminalGridsLock) { sessionKey !in activeTerminalSessions }
        }
        if (!stillUntracked) return
        terminalTransport.unsubscribe(sessionKey)
        val readdedDuringSend = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (activeTerminalTransport !== terminalTransport) return
            synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
        }
        if (readdedDuringSend) {
            terminalTransport.subscribe(
                key = sessionKey,
                epoch = null,
                after = 0,
                size = TerminalSize(cols = 88, rows = 26),
                takeover = false,
            )
        }
    }

    private fun handleInteractionRemoved(
        interactionId: String,
        fallbackSessionKey: SessionKey? = null,
        expectedHubGen: Long? = null,
        expectedHubScope: HubScope? = null,
        chatTransport: ChatTransport? = null,
        childScope: CoroutineScope? = null,
        reloadResolvedSession: Boolean = false,
    ) {
        var keyToLoadNext: SessionKey? = null
        var keyToReloadResolved: SessionKey? = null
        val delta = synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            if (expectedHubScope != null && activeHubScope !== expectedHubScope) return
            var removedSessionKey: SessionKey? = null
            var previousSubwindowKey: SessionKey? = null
            var nextSubwindowKey: SessionKey? = null
            var reviewerAdvanced = false
            _state.update { current ->
                removedSessionKey = current.pendingInteractions.firstOrNull { it.id == interactionId }?.sessionKey
                previousSubwindowKey = subwindowSessionKey(current)
                val remaining = current.pendingInteractions.filterNot { it.id == interactionId }
                val nextSubwindow = when (val mode = current.subwindowMode) {
                    is SubwindowMode.NeedsYouReviewer -> {
                        val stale = mode.interactionId == interactionId ||
                            (mode.interactionId != null && remaining.none { it.id == mode.interactionId })
                        if (stale) {
                            val nextActionable = current.copy(pendingInteractions = remaining)
                                .actionableInteractions
                                .firstOrNull()
                            reviewerAdvanced = true
                            SubwindowMode.NeedsYouReviewer(nextActionable?.id)
                        } else {
                            reviewerAdvanced = false
                            mode
                        }
                    }
                    else -> {
                        reviewerAdvanced = false
                        mode
                    }
                }
                val updated = current.copy(
                    pendingInteractions = remaining,
                    subwindowMode = nextSubwindow,
                    selectedAgentSessionKey = if (reviewerAdvanced) {
                        val nextId = (nextSubwindow as? SubwindowMode.NeedsYouReviewer)?.interactionId
                        remaining.firstOrNull { it.id == nextId }?.sessionKey ?: current.selectedAgentSessionKey
                    } else {
                        current.selectedAgentSessionKey
                    },
                )
                nextSubwindowKey = subwindowSessionKey(updated)
                updated
            }
            val departedKeys = buildSet {
                removedSessionKey?.let(::add)
                fallbackSessionKey?.let(::add)
                previousSubwindowKey?.let(::add)
            }
            val nextKey = nextSubwindowKey
            val subscribeNext = if (reviewerAdvanced && nextKey != null && nextKey != previousSubwindowKey) nextKey else null
            keyToLoadNext = subscribeNext
            val computedDelta = buildCleanupDeltaLocked(
                candidateKeys = departedKeys,
                subscribeKey = subscribeNext,
            )
            val resolvedKey = removedSessionKey ?: fallbackSessionKey
            if (reloadResolvedSession && resolvedKey != null && resolvedKey != subscribeNext) {
                val stillRelevant = synchronized(terminalGridsLock) {
                    isSessionInUseLocked(_state.value, resolvedKey)
                }
                if (stillRelevant) {
                    keyToReloadResolved = resolvedKey
                }
            }
            computedDelta
        }
        dispatchWireDelta(delta)
        keyToLoadNext?.let { nextKey ->
            if (expectedHubGen != null && expectedHubScope != null && chatTransport != null && childScope != null) {
                loadSessionItemsFor(nextKey, expectedHubGen, chatTransport, expectedHubScope, childScope)
            } else {
                loadSessionItems(nextKey)
            }
        }
        keyToReloadResolved?.let { resolvedKey ->
            if (expectedHubGen != null && expectedHubScope != null && chatTransport != null && childScope != null) {
                loadSessionItemsFor(resolvedKey, expectedHubGen, chatTransport, expectedHubScope, childScope)
            } else {
                loadSessionItems(resolvedKey)
            }
        }
    }

    private fun ensureTerminalPreview(sessionKey: SessionKey) {
        val hubGen: Long
        val liveTerminal: HubTerminalTransport?
        val hubScope: HubScope?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            hubGen = lifecycleGen
            liveTerminal = activeTerminalTransport
            hubScope = activeHubScope
            activeScope = hubCoroutineScope ?: scope
            if (liveTerminal != null) {
                val current = _state.value
                synchronized(terminalGridsLock) {
                    val terminalExpected = isTerminalInUseLocked(current, sessionKey) ||
                        current.poppedAgentWindowKey == sessionKey
                    if (!terminalExpected) return
                    activeTerminalSessions += sessionKey
                }
            }
        }
        if (liveTerminal != null) {
            activeScope.launch {
                runCatching { liveTerminal.screen(sessionKey) }.onSuccess { screen ->
                    synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen || activeHubScope !== hubScope) return@onSuccess
                        val snapshot = synchronized(terminalGridsLock) {
                            if (sessionKey !in activeTerminalSessions) return@onSuccess
                            val grid = terminalGrids.getOrPut(sessionKey) { ScrollbackGrid() }
                            grid.apply(
                                full = true,
                                cols = 88,
                                rows = 26,
                                bytes = screen.text.toByteArray(),
                                keep = false,
                            )
                            buildTerminalSnapshotLocked(grid, isLive = true)
                        }
                        publishTerminalSnapshot(sessionKey, snapshot)
                    }
                }
                val subscribed = subscribeTerminalIfStillTracked(
                    hubGen = hubGen,
                    connection = null,
                    terminalTransport = liveTerminal,
                    sessionKey = sessionKey,
                )
                if (!subscribed) {
                    synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen || activeHubScope !== hubScope) return@launch
                        if (sessionKey in _state.value.terminalSnapshots) return@launch
                        val fallbackSnapshot = synchronized(terminalGridsLock) {
                            if (sessionKey !in activeTerminalSessions) return@launch
                            val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                            buildTerminalSnapshotLocked(grid, isLive = false)
                        }
                        publishTerminalSnapshot(sessionKey, fallbackSnapshot)
                    }
                }
            }
            return
        }
        val snapshot = synchronized(terminalGridsLock) {
            val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
            buildTerminalSnapshotLocked(grid, isLive = false)
        }
        publishTerminalSnapshot(sessionKey, snapshot)
    }

    private fun createDemoTerminalGrid(sessionKey: SessionKey): ScrollbackGrid {
        val session = _state.value.sessions.firstOrNull { it.key == sessionKey }
        val title = session?.displayTitle ?: sessionKey.sessionId
        val machine = _state.value.machines.firstOrNull { it.id == sessionKey.machineId }?.displayName
            ?: sessionKey.machineId
        val sample = buildString {
            append("persona-node · ").append(machine).append(" · ").append(title).append("\r\n")
            append("------------------------------------------------------------\r\n")
            append("$ git status -sb\r\n")
            append("## main...origin/main\r\n")
            append("$ ./gradlew :spacepro:testDebugUnitTest\r\n")
            append("BUILD SUCCESSFUL in 4s\r\n")
            append("agent> Waiting for approval in Spatial Subwindow...\r\n")
            append("$ ")
        }
        return ScrollbackGrid().apply {
            apply(full = true, cols = 88, rows = 26, bytes = sample.toByteArray(), keep = false)
        }
    }

    internal fun applyTerminalEvent(event: TerminalEvent, expectedHubGen: Long? = null) {
        val key = SessionKey(event.machineId, event.sessionId)
        if (event.streamEnded) {
            synchronized(hubStorageLock) {
                if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
                _state.update { current ->
                    val prev = current.terminalSnapshots[key]
                    val updated = if (prev != null) {
                        current.terminalSnapshots + (key to prev.copy(isLive = false))
                    } else {
                        current.terminalSnapshots
                    }
                    current.copy(
                        terminalSnapshots = updated,
                        bannerNotice = event.error?.takeIf(String::isNotBlank) ?: current.bannerNotice,
                    )
                }
            }
            return
        }
        val bytes = event.frameBytes ?: return
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && lifecycleGen != expectedHubGen) return
            val snapshot = synchronized(terminalGridsLock) {
                val grid = terminalGrids.getOrPut(key) { ScrollbackGrid() }
                val cols = (if (event.cols > 0) event.cols else grid.cols.coerceAtLeast(88)).coerceIn(1, MAX_TERMINAL_DIM)
                val rows = (if (event.rows > 0) event.rows else grid.rows.coerceAtLeast(26)).coerceIn(1, MAX_TERMINAL_DIM)
                grid.apply(
                    full = event.full,
                    cols = cols,
                    rows = rows,
                    bytes = bytes,
                    keep = !event.full,
                )
                buildTerminalSnapshotLocked(grid, isLive = true)
            }
            publishTerminalSnapshot(key, snapshot)
        }
    }

    private fun buildTerminalSnapshotLocked(grid: ScrollbackGrid, isLive: Boolean): TerminalSnapshot {
        val shown = TerminalText.shownRows(grid.screen, grid.cursor?.row)
        val plain = TerminalText.readable(TerminalText.plain(grid.screen.take(shown)))
        return TerminalSnapshot(
            cols = grid.cols,
            rows = grid.rows,
            lines = plain.lines(),
            isLive = isLive,
        )
    }

    private fun publishTerminalSnapshot(sessionKey: SessionKey, snapshot: TerminalSnapshot) {
        _state.update { current ->
            current.copy(terminalSnapshots = current.terminalSnapshots + (sessionKey to snapshot))
        }
    }

    private fun createHubCoroutineScopeLocked(): CoroutineScope {
        hubJob?.cancel()
        val childJob = SupervisorJob(scope.coroutineContext[Job])
        val childScope = CoroutineScope(scope.coroutineContext + childJob)
        hubJob = childJob
        hubCoroutineScope = childScope
        return childScope
    }

    private data class LiveHubActivation(
        val generation: Long,
        val connection: OkHttpHubConnection,
        val previousResources: Pair<DemoHub?, OkHttpHubConnection?>,
    )

    private fun connectLiveHubLocked(
        hubId: String,
        address: String,
        token: String,
        fingerprint: String?,
        deviceId: String?,
        candidates: List<String> = emptyList(),
        systemOrigins: Set<String> = emptySet(),
    ): LiveHubActivation? {
        val allowedUrls = filterAllowedHubUrls(address, candidates)
        if (allowedUrls.isEmpty()) return null
        val activeAddress = allowedUrls.first()
        val previousResources = teardownActiveHubLocked(cancelPairing = false)
        val hubGen = lifecycleGen
        val childScope = createHubCoroutineScopeLocked()
        val hubScope = HubScope(hubId, UUID.randomUUID().toString())
        val endpoints = allowedUrls.map { Endpoint(it, "manual") }
        val config = HubConnectionConfig(
            hubId = hubId,
            fingerprint = fingerprint,
            token = token,
            endpoints = endpoints,
            version = BuildConfig.VERSION_NAME,
            systemOrigins = systemOrigins,
            deviceId = deviceId,
        )
        lateinit var chatTransport: HubChatTransport
        lateinit var messageTransport: HttpMessageTransport
        lateinit var terminalTransport: HubTerminalTransport
        val connection = OkHttpHubConnection(
            config = config,
            initialNetwork = HubNetwork(id = "spacepro", available = true),
            onReady = { conn ->
                refreshLiveSnapshot(
                    hubGen = hubGen,
                    connection = conn,
                    hubScope = hubScope,
                    childScope = childScope,
                    chatTransport = chatTransport,
                    messageTransport = messageTransport,
                    terminalTransport = terminalTransport,
                )
            },
            connectOnCreation = false,
        )
        chatTransport = HubChatTransport(connection)
        messageTransport = HttpMessageTransport(hubScope, connection, childScope)
        terminalTransport = HubTerminalTransport(connection)

        activeLiveConnection = connection
        activeChatTransport = chatTransport
        activeMessageTransport = messageTransport
        activeTerminalTransport = terminalTransport
        activeHubScope = hubScope
        activeHubUrl = activeAddress
        activeToken = token
        activeFingerprint = fingerprint
        activeSystemOrigins = systemOrigins

        _state.update { current ->
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(activeAddress, hubId, ConnectionState.Connecting),
                primaryDestination = current.primaryDestination,
                selectedLanguageTag = current.selectedLanguageTag,
            )
        }

        attachHubCollectorsLocked(
            connection = connection,
            hubGen = hubGen,
            activeScope = childScope,
            chatTransport = chatTransport,
            hubScope = hubScope,
        )
        connectionStateJob?.cancel()
        connectionStateJob = childScope.launch {
            connection.state.collect { connState ->
                synchronized(hubStorageLock) {
                    if (lifecycleGen != hubGen || activeLiveConnection !== connection) return@collect
                    _state.update { current ->
                        val mode = current.workspaceMode as? WorkspaceMode.Live ?: return@update current
                        current.copy(workspaceMode = mode.copy(connectionState = connState))
                    }
                }
            }
        }
        return LiveHubActivation(
            generation = hubGen,
            connection = connection,
            previousResources = previousResources,
        )
    }

    private data class SnapshotReconcileResult(
        val newlySelectedAssistant: SessionKey?,
        val reviewerChanged: Boolean,
        val nextReviewerKey: SessionKey?,
        val sessionsToSubscribe: List<SessionKey>,
        val terminalsToResubscribe: List<SessionKey>,
    )

    private fun reconcileLiveSnapshotLocked(
        machines: List<Machine>?,
        sessions: List<Session>?,
        interactions: List<Interaction>?,
    ): SnapshotReconcileResult {
        var newlySelectedAssistant: SessionKey? = null
        var departedReviewerKey: SessionKey? = null
        var nextReviewerKey: SessionKey? = null
        var reviewerChanged = false
        val initialAssistant = sessions?.firstOrNull { it.assistant }
        _state.update { current ->
            newlySelectedAssistant = if (sessions != null && current.selectedAssistantSessionKey == null) {
                initialAssistant?.key
            } else {
                null
            }
            val previousReviewerKey = subwindowSessionKey(current)
            val nextSubwindow = if (interactions != null) {
                when (val mode = current.subwindowMode) {
                    is SubwindowMode.NeedsYouReviewer -> {
                        val stale = mode.interactionId != null && interactions.none { it.id == mode.interactionId }
                        if (stale) {
                            val nextActionable = current.copy(pendingInteractions = interactions)
                                .actionableInteractions
                                .firstOrNull()
                            reviewerChanged = true
                            SubwindowMode.NeedsYouReviewer(nextActionable?.id)
                        } else {
                            reviewerChanged = false
                            mode
                        }
                    }
                    else -> {
                        reviewerChanged = false
                        mode
                    }
                }
            } else {
                reviewerChanged = false
                current.subwindowMode
            }
            val updatedPending = interactions ?: current.pendingInteractions
            val updated = current.copy(
                machines = machines ?: current.machines,
                sessions = sessions ?: current.sessions,
                selectedAssistantSessionKey = current.selectedAssistantSessionKey ?: if (sessions != null) initialAssistant?.key else null,
                pendingInteractions = updatedPending,
                subwindowMode = nextSubwindow,
                selectedAgentSessionKey = if (reviewerChanged) {
                    val nextId = (nextSubwindow as? SubwindowMode.NeedsYouReviewer)?.interactionId
                    updatedPending.firstOrNull { it.id == nextId }?.sessionKey ?: current.selectedAgentSessionKey
                } else {
                    current.selectedAgentSessionKey
                },
            )
            nextReviewerKey = subwindowSessionKey(updated)
            departedReviewerKey = if (interactions != null && reviewerChanged && previousReviewerKey != nextReviewerKey) {
                previousReviewerKey
            } else {
                null
            }
            updated
        }
        val currentAfter = _state.value
        val subPair = synchronized(terminalGridsLock) {
            departedReviewerKey?.let { departed ->
                if (!isTerminalInUseLocked(currentAfter, departed)) {
                    activeTerminalSessions.remove(departed)
                }
                if (!isSessionInUseLocked(currentAfter, departed)) {
                    subscribedSessions.remove(departed)
                }
            }
            newlySelectedAssistant?.let { subscribedSessions += it }
            if (reviewerChanged) {
                nextReviewerKey?.let { subscribedSessions += it }
            }
            subscribedSessions.toList() to activeTerminalSessions.toList()
        }
        return SnapshotReconcileResult(
            newlySelectedAssistant = newlySelectedAssistant,
            reviewerChanged = reviewerChanged,
            nextReviewerKey = nextReviewerKey,
            sessionsToSubscribe = subPair.first,
            terminalsToResubscribe = subPair.second,
        )
    }

    private suspend fun refreshLiveSnapshot(
        hubGen: Long,
        connection: OkHttpHubConnection,
        hubScope: HubScope,
        childScope: CoroutineScope,
        chatTransport: ChatTransport,
        messageTransport: HttpMessageTransport,
        terminalTransport: HubTerminalTransport,
    ) {
        if (!isCurrentLiveConnection(hubGen, connection)) return
        val machines: List<Machine>? = try {
            chatTransport.machines()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        val sessions: List<Session>? = try {
            chatTransport.sessions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        val interactions: List<Interaction>? = try {
            chatTransport.interactions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        val reconciled = synchronized(hubStorageLock) {
            if (lifecycleGen != hubGen || activeLiveConnection !== connection) return
            reconcileLiveSnapshotLocked(
                machines = machines,
                sessions = sessions,
                interactions = interactions,
            )
        }
        if (!isCurrentLiveConnection(hubGen, connection)) return
        messageTransport.onReady()
        reconciled.newlySelectedAssistant?.let { key ->
            loadSessionItemsFor(
                sessionKey = key,
                hubGen = hubGen,
                transport = chatTransport,
                hubScope = hubScope,
                activeScope = childScope,
            )
        }
        if (reconciled.reviewerChanged) {
            reconciled.nextReviewerKey?.let { key ->
                loadSessionItemsFor(
                    sessionKey = key,
                    hubGen = hubGen,
                    transport = chatTransport,
                    hubScope = hubScope,
                    activeScope = childScope,
                )
            }
        }
        // Re-subscribe only sessions/terminals still tracked under hubStorageLock -> terminalGridsLock.
        reconciled.sessionsToSubscribe.forEach { key ->
            if (!isCurrentLiveConnection(hubGen, connection)) return
            sendSessionSubscribeIfStillTracked(connection, key, hubGen)
        }
        reconciled.terminalsToResubscribe.forEach { key ->
            if (!isCurrentLiveConnection(hubGen, connection)) return
            subscribeTerminalIfStillTracked(
                hubGen = hubGen,
                connection = connection,
                terminalTransport = terminalTransport,
                sessionKey = key,
            )
        }
    }

    private fun attachHubCollectorsLocked(
        connection: HubConnection,
        hubGen: Long,
        activeScope: CoroutineScope,
        chatTransport: ChatTransport,
        hubScope: HubScope,
    ) {
        eventCollectorJob?.cancel()
        eventCollectorJob = activeScope.launch {
            connection.events.collect { event ->
                if (!isCurrentHubGen(hubGen)) return@collect
                when (event) {
                    is MachinesEvent -> synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen) return@collect
                        _state.update { it.copy(machines = event.machines) }
                    }
                    is SessionsEvent -> synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen) return@collect
                        _state.update { current ->
                            val others = current.sessions.filterNot { it.machineId == event.machineId }
                            current.copy(sessions = others + event.sessions)
                        }
                    }
                    is ItemsEvent -> synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen) return@collect
                        _state.update { current ->
                            val key = SessionKey(event.machineId, event.sessionId)
                            val merged = mergeSessionItems(current.itemsBySession[key].orEmpty(), event.items)
                            current.copy(itemsBySession = current.itemsBySession + (key to merged))
                        }
                    }
                    is InteractionEvent -> synchronized(hubStorageLock) {
                        if (lifecycleGen != hubGen) return@collect
                        _state.update { current ->
                            val others = current.pendingInteractions.filterNot { it.id == event.interaction.id }
                            current.copy(pendingInteractions = others + event.interaction)
                        }
                    }
                    is InteractionResolvedEvent -> handleInteractionRemoved(
                        interactionId = event.id,
                        expectedHubGen = hubGen,
                        expectedHubScope = hubScope,
                        chatTransport = chatTransport,
                        childScope = activeScope,
                        reloadResolvedSession = false,
                    )
                    is TerminalEvent -> applyTerminalEvent(event, expectedHubGen = hubGen)
                    else -> Unit
                }
            }
        }
    }

    private fun teardownActiveHubLocked(cancelPairing: Boolean = true): Pair<DemoHub?, OkHttpHubConnection?> {
        lifecycleGen += 1
        if (cancelPairing) {
            pairingJob?.cancel()
            pairingJob = null
        }
        eventCollectorJob?.cancel()
        noticeCollectorJob?.cancel()
        connectionStateJob?.cancel()
        hubJob?.cancel()
        eventCollectorJob = null
        noticeCollectorJob = null
        connectionStateJob = null
        hubJob = null
        hubCoroutineScope = null
        val previousDemo = activeDemoHub
        activeDemoHub = null
        val previousLive = activeLiveConnection
        activeLiveConnection = null
        activeChatTransport = null
        activeMessageTransport = null
        activeTerminalTransport = null
        activeHubScope = null
        activeHubUrl = null
        activeToken = null
        activeFingerprint = null
        activeSystemOrigins = emptySet()
        synchronized(terminalGridsLock) {
            terminalGrids.clear()
            subscribedSessions.clear()
            activeTerminalSessions.clear()
            retryOpIds.clear()
        }
        return previousDemo to previousLive
    }

    private fun persistPairedHub(
        context: Context,
        hubId: String,
        address: String,
        token: String,
        fingerprint: String?,
        deviceId: String?,
        candidates: List<String> = emptyList(),
        systemOrigins: Set<String> = emptySet(),
    ): Boolean = SecureHubStore.save(
        context,
        SecureHubStore.StoredHub(
            hubId = hubId,
            address = address,
            token = token,
            fingerprint = fingerprint,
            deviceId = deviceId,
            candidates = candidates,
            systemOrigins = systemOrigins,
        ),
    )

    private fun clearPersistedHub(context: Context) {
        SecureHubStore.clear(context)
    }

    private fun restoreSavedHubIfPresent(context: Context) {
        val activation = synchronized(hubStorageLock) {
            if (activeLiveConnection != null || activeDemoHub != null || pairingJob != null) return
            val stored = SecureHubStore.load(context) ?: return
            connectLiveHubLocked(
                hubId = stored.hubId,
                address = stored.address,
                token = stored.token,
                fingerprint = stored.fingerprint,
                deviceId = stored.deviceId,
                candidates = stored.candidates,
                systemOrigins = stored.systemOrigins,
            ) ?: return
        }
        activation.previousResources.first?.close()
        activation.previousResources.second?.close()
        if (isCurrentLiveConnection(activation.generation, activation.connection)) {
            activation.connection.reconnect()
        }
    }

    internal fun activeTerminalSessionsSnapshot(): Set<SessionKey> =
        synchronized(terminalGridsLock) { activeTerminalSessions.toSet() }

    internal fun subscribedSessionsSnapshot(): Set<SessionKey> =
        synchronized(terminalGridsLock) { subscribedSessions.toSet() }

    internal fun currentLifecycleGenForTest(): Long =
        synchronized(hubStorageLock) { lifecycleGen }

    internal fun seedTestStateForTest(
        state: SpatialUiState,
        subscribed: Set<SessionKey> = emptySet(),
        activeTerminals: Set<SessionKey> = emptySet(),
    ) {
        synchronized(hubStorageLock) {
            _state.value = state
            synchronized(terminalGridsLock) {
                subscribedSessions.clear()
                subscribedSessions += subscribed
                activeTerminalSessions.clear()
                activeTerminalSessions += activeTerminals
            }
        }
    }

    internal fun applyInteractionResolvedForTest(interactionId: String) {
        handleInteractionRemoved(interactionId = interactionId)
    }

    internal fun reconcileLiveSnapshotForTest(
        machines: List<Machine>? = null,
        sessions: List<Session>? = null,
        interactions: List<Interaction>? = null,
    ) {
        synchronized(hubStorageLock) {
            reconcileLiveSnapshotLocked(
                machines = machines,
                sessions = sessions,
                interactions = interactions,
            )
        }
    }

    companion object {
        private const val MAX_TERMINAL_DIM = 1000
        val shared: SpatialAppController = SpatialAppController()

        internal fun mergeSessionItems(existing: List<Item>, incoming: List<Item>): List<Item> =
            (existing + incoming)
                .associateBy { it.id }
                .values
                .sortedBy { it.seq }

        internal fun filterAllowedHubUrls(address: String, candidates: List<String> = emptyList()): List<String> =
            (listOf(address) + candidates)
                .mapNotNull { raw ->
                    PairingInputParser.normalizeUrl(raw)?.takeIf(RfbProtocol::isAllowedHubScreenUrl)
                }
                .distinct()
    }
}
