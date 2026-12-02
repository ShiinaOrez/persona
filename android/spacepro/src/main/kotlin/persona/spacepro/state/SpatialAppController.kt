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
import kotlinx.coroutines.withContext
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
        val previous = _state.value.selectedAssistantSessionKey
        _state.update { it.copy(selectedAssistantSessionKey = sessionKey, settingsOpen = false) }
        if (previous != null && previous != sessionKey) {
            unsubscribeSessionIfUnused(previous)
        }
        subscribeSessionLive(sessionKey)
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
        val previous = subwindowSessionKey(_state.value)
        _state.update {
            it.copy(
                selectedAgentSessionKey = sessionKey,
                subwindowMode = SubwindowMode.AgentInspector(sessionKey, tab),
            )
        }
        // Unsubscribe AFTER state updates so stillOpenInMain reflects the new subwindow target.
        if (previous != null && previous != sessionKey) {
            unsubscribeTerminalIfUnused(previous)
            unsubscribeSessionIfUnused(previous)
        }
        subscribeSessionLive(sessionKey)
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
        val closingKey = subwindowSessionKey(_state.value)
        _state.update { it.copy(subwindowMode = SubwindowMode.None) }
        if (closingKey != null) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
    }

    fun openPicoHooksSubwindow() {
        val closingKey = subwindowSessionKey(_state.value)
        _state.update { it.copy(subwindowMode = SubwindowMode.PicoHooks) }
        if (closingKey != null) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
    }

    /** Matches visionOS Needs You behavior: jumps to oldest pending interaction, or cycles to the next one. */
    fun reviewNextNeedsYou() {
        val closingKey = subwindowSessionKey(_state.value)
        val pending = _state.value.actionableInteractions
        if (pending.isEmpty()) {
            _state.update { it.copy(subwindowMode = SubwindowMode.NeedsYouReviewer(null)) }
            if (closingKey != null) {
                unsubscribeTerminalIfUnused(closingKey)
                unsubscribeSessionIfUnused(closingKey)
            }
            return
        }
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
        if (closingKey != null && closingKey != next.sessionKey) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
        subscribeSessionLive(next.sessionKey)
        loadSessionItems(next.sessionKey)
    }

    fun popOutAgentWindow(context: Context, sessionKey: SessionKey) {
        _state.update {
            it.copy(
                selectedAgentSessionKey = sessionKey,
                poppedAgentWindowKey = sessionKey,
            )
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
        PicoOsHooks.openDetachedAgentWindow(context, sessionKey.machineId, sessionKey.sessionId)
    }

    fun attachDetachedAgentWindow(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            detachedAgentWindows += sessionKey
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
    }

    fun detachAgentWindow(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            detachedAgentWindows -= sessionKey
        }
        unsubscribeTerminalIfUnused(sessionKey)
        unsubscribeSessionIfUnused(sessionKey)
    }

    fun openRemoteScreenWindow(context: Context, machine: Machine) {
        val isDemo = _state.value.workspaceMode == WorkspaceMode.Demo
        val existing = _state.value.remoteScreenTargets[machine.id]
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
        teardownActiveHub()
        val childScope = createHubCoroutineScope()
        val localizedContext = SpatialLocale.wrapContext(context)
        childScope.launch {
            val demo = DemoHub.fromAssets(localizedContext, childScope)
            activeDemoHub = demo
            activeChatTransport = demo
            activeMessageTransport = demo
            activeHubScope = demo.hubScope
            activeHubUrl = null
            activeToken = null
            activeFingerprint = null
            activeSystemOrigins = emptySet()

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

            initialAssistant?.key?.let(::loadSessionItems)
            initialAgent?.key?.let { key ->
                loadSessionItems(key)
                ensureTerminalPreview(key)
            }

            attachHubCollectors(demo)
            noticeCollectorJob = childScope.launch {
                demo.notices.collect { note ->
                    _state.update { it.copy(bannerNotice = note) }
                }
            }
            demo.reconnect()
        }
    }

    fun exitDemo() {
        teardownActiveHub()
        _state.update {
            SpatialUiState(
                selectedLanguageTag = it.selectedLanguageTag,
                workspaceMode = WorkspaceMode.Unpaired,
            )
        }
    }

    fun onQrPairingScanned(context: Context, scannedText: String, confirmedReplace: Boolean = false) {
        val hasExistingHub = _state.value.workspaceMode is WorkspaceMode.Live ||
            SecureHubStore.hasStoredHub(context) ||
            SecureHubStore.load(context) != null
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
        pairingJob?.cancel()
        val job = scope.launch(start = CoroutineStart.LAZY) {
            val thisJob = coroutineContext[Job]
            _state.update {
                it.copy(
                    pairingStatus = PairingStatus.Connecting("probe"),
                    pendingPairLinkConfirmation = null,
                )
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
                    if (isActive && pairingJob === thisJob) {
                        _state.update { it.copy(pairingStatus = PairingStatus.Connecting(progress.stage.name)) }
                    }
                }
                // Fence persistence against concurrent disconnectHub / enterDemo / newer pairing.
                val persisted = synchronized(hubStorageLock) {
                    if (!isActive || pairingJob !== thisJob) return@synchronized null
                    persistPairedHub(
                        context = context,
                        hubId = paired.hubId,
                        address = paired.address,
                        token = paired.token,
                        fingerprint = paired.fingerprint,
                        deviceId = paired.deviceId,
                        candidates = paired.candidates,
                        systemOrigins = paired.systemOrigins,
                    )
                } ?: return@launch
                if (!persisted) {
                    _state.update {
                        it.copy(pairingStatus = PairingStatus.Failed("secure_storage_unavailable"))
                    }
                    return@launch
                }
                if (!isActive || pairingJob !== thisJob) return@launch
                connectLiveHub(
                    hubId = paired.hubId,
                    address = paired.address,
                    token = paired.token,
                    fingerprint = paired.fingerprint,
                    deviceId = paired.deviceId,
                    candidates = paired.candidates,
                    systemOrigins = paired.systemOrigins,
                )
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isActive && pairingJob === thisJob) {
                    _state.update {
                        it.copy(pairingStatus = PairingStatus.Failed(error.message ?: error.javaClass.simpleName))
                    }
                }
            } finally {
                client?.close()
                if (pairingJob === thisJob) {
                    pairingJob = null
                }
            }
        }
        pairingJob = job
        job.start()
    }

    fun disconnectHub(context: Context) {
        synchronized(hubStorageLock) {
            pairingJob?.cancel()
            pairingJob = null
            clearPersistedHub(context)
        }
        teardownActiveHub()
        _state.update {
            SpatialUiState(
                selectedLanguageTag = it.selectedLanguageTag,
                workspaceMode = WorkspaceMode.Unpaired,
            )
        }
    }

    fun sendMessage(sessionKey: SessionKey, rawText: String) {
        val text = rawText.trim()
        val transport = activeMessageTransport ?: return
        val hubScope = activeHubScope ?: return
        val activeScope = hubCoroutineScope ?: scope
        if (text.isEmpty()) return

        // Reuse the same opId/clientMessageId when retrying an identical restored draft after NoReceipt.
        val clientMsgId = synchronized(terminalGridsLock) {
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
            if (activeHubScope !== hubScope) return@launch
            when (result) {
                MessageTransportResult.Accepted, MessageTransportResult.Kept -> {
                    synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Delivered) else it
                        }
                        current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                    }
                    loadSessionItems(sessionKey)
                }
                MessageTransportResult.Held -> {
                    synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Held) else it
                        }
                        current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                    }
                    loadSessionItems(sessionKey)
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
    }

    fun resolveInteraction(
        interaction: Interaction,
        action: AnswerAction,
        draft: AnswerDraft = AnswerDraft(),
    ) {
        val transport = activeChatTransport ?: return
        val hubScope = activeHubScope ?: return
        val activeScope = hubCoroutineScope ?: scope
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
                if (activeHubScope !== hubScope) return@onSuccess
                _state.update { current ->
                    val remaining = current.pendingInteractions.filterNot { it.id == interaction.id }
                    val nextSubwindow = when (val mode = current.subwindowMode) {
                        is SubwindowMode.NeedsYouReviewer -> {
                            val nextId = remaining.firstOrNull { !it.isDisplayMirror && !it.isSupervisorHeld }?.id
                            SubwindowMode.NeedsYouReviewer(nextId)
                        }
                        else -> mode
                    }
                    current.copy(
                        pendingInteractions = remaining,
                        subwindowMode = nextSubwindow,
                    )
                }
                loadSessionItems(interaction.sessionKey)
            }.onFailure { err ->
                if (activeHubScope !== hubScope) return@onFailure
                _state.update { it.copy(bannerNotice = err.message ?: err.javaClass.simpleName) }
            }
        }
    }

    fun sendTerminalKeys(sessionKey: SessionKey, keys: List<String>, text: String = "") {
        val liveTerminal = activeTerminalTransport
        val hubScope = activeHubScope
        val activeScope = hubCoroutineScope ?: scope
        if (liveTerminal != null) {
            activeScope.launch {
                val failed = runCatching { liveTerminal.keys(sessionKey, keys, text) }.exceptionOrNull()
                if (failed != null && activeHubScope === hubScope) {
                    _state.update { it.copy(bannerNotice = failed.message ?: failed.javaClass.simpleName) }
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

    fun loadSessionItems(sessionKey: SessionKey) {
        val transport = activeChatTransport ?: return
        val hubScope = activeHubScope
        val activeScope = hubCoroutineScope ?: scope
        activeScope.launch {
            runCatching {
                transport.items(sessionKey, ItemsQuery())
            }.onSuccess { response ->
                if (activeHubScope !== hubScope) return@onSuccess
                _state.update { current ->
                    current.copy(itemsBySession = current.itemsBySession + (sessionKey to response.items))
                }
            }
        }
    }

    private fun subscribeSessionLive(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            subscribedSessions += sessionKey
        }
        val conn = activeLiveConnection ?: return
        sendSessionSubscribe(conn, sessionKey)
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

    private fun unsubscribeSessionIfUnused(sessionKey: SessionKey) {
        val current = _state.value
        val usedByAssistant = current.selectedAssistantSessionKey == sessionKey
        val usedByInspector = (current.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val usedByReviewer = (current.subwindowMode as? SubwindowMode.NeedsYouReviewer)?.interactionId?.let { id ->
            current.pendingInteractions.firstOrNull { it.id == id }?.sessionKey == sessionKey
        } == true
        val shouldUnsubscribe = synchronized(terminalGridsLock) {
            val usedByDetached = sessionKey in detachedAgentWindows
            if (!usedByAssistant && !usedByInspector && !usedByReviewer && !usedByDetached && subscribedSessions.remove(sessionKey)) {
                true
            } else {
                false
            }
        }
        if (shouldUnsubscribe) {
            activeLiveConnection?.send(
                buildJsonObject {
                    put("type", "unsubscribe")
                    put("machine_id", sessionKey.machineId)
                    put("session_id", sessionKey.sessionId)
                },
            )
        }
    }

    private fun unsubscribeTerminalIfUnused(sessionKey: SessionKey) {
        val stillOpenInMain = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val shouldUnsubscribe = synchronized(terminalGridsLock) {
            val stillDetached = sessionKey in detachedAgentWindows
            if (!stillOpenInMain && !stillDetached && activeTerminalSessions.remove(sessionKey)) {
                true
            } else {
                false
            }
        }
        if (shouldUnsubscribe) {
            activeTerminalTransport?.unsubscribe(sessionKey)
        }
    }

    private fun ensureTerminalPreview(sessionKey: SessionKey) {
        val liveTerminal = activeTerminalTransport
        val hubScope = activeHubScope
        val activeScope = hubCoroutineScope ?: scope
        if (liveTerminal != null) {
            synchronized(terminalGridsLock) {
                activeTerminalSessions += sessionKey
            }
            activeScope.launch {
                runCatching { liveTerminal.screen(sessionKey) }.onSuccess { screen ->
                    val stillActive = synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
                    if (activeHubScope !== hubScope || !stillActive) return@onSuccess
                    val snapshot = synchronized(terminalGridsLock) {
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
                val stillActive = synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
                if (activeHubScope !== hubScope || !stillActive) return@launch
                val subscribed = liveTerminal.subscribe(
                    key = sessionKey,
                    epoch = null,
                    after = 0,
                    size = TerminalSize(cols = 88, rows = 26),
                    takeover = false,
                )
                if (!subscribed && sessionKey !in _state.value.terminalSnapshots) {
                    val snapshot = synchronized(terminalGridsLock) {
                        val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                        buildTerminalSnapshotLocked(grid, isLive = false)
                    }
                    publishTerminalSnapshot(sessionKey, snapshot)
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

    internal fun applyTerminalEvent(event: TerminalEvent) {
        val key = SessionKey(event.machineId, event.sessionId)
        if (event.streamEnded) {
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
            return
        }
        val bytes = event.frameBytes ?: return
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

    private fun createHubCoroutineScope(): CoroutineScope {
        hubJob?.cancel()
        val childJob = SupervisorJob(scope.coroutineContext[Job])
        val childScope = CoroutineScope(scope.coroutineContext + childJob)
        hubJob = childJob
        hubCoroutineScope = childScope
        return childScope
    }

    private fun connectLiveHub(
        hubId: String,
        address: String,
        token: String,
        fingerprint: String?,
        deviceId: String?,
        candidates: List<String> = emptyList(),
        systemOrigins: Set<String> = emptySet(),
    ) {
        teardownActiveHub(cancelPairing = false)
        val childScope = createHubCoroutineScope()
        val hubScope = HubScope(hubId, UUID.randomUUID().toString())
        val endpoints = (listOf(address) + candidates)
            .map(String::trim)
            .filter(String::isNotEmpty)
            .distinct()
            .map { Endpoint(it, "manual") }
        val config = HubConnectionConfig(
            hubId = hubId,
            fingerprint = fingerprint,
            token = token,
            endpoints = endpoints,
            version = BuildConfig.VERSION_NAME,
            systemOrigins = systemOrigins,
            deviceId = deviceId,
        )
        val connection = OkHttpHubConnection(
            config = config,
            initialNetwork = HubNetwork(id = "spacepro", available = true),
            onReady = { conn ->
                refreshLiveSnapshot(conn)
            },
        )
        val chatTransport = HubChatTransport(connection)
        val messageTransport = HttpMessageTransport(hubScope, connection, childScope)
        val terminalTransport = HubTerminalTransport(connection)

        activeLiveConnection = connection
        activeChatTransport = chatTransport
        activeMessageTransport = messageTransport
        activeTerminalTransport = terminalTransport
        activeHubScope = hubScope
        activeHubUrl = address
        activeToken = token
        activeFingerprint = fingerprint
        activeSystemOrigins = systemOrigins

        _state.update { current ->
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(address, hubId, ConnectionState.Connecting),
                primaryDestination = current.primaryDestination,
                selectedLanguageTag = current.selectedLanguageTag,
            )
        }

        attachHubCollectors(connection)
        connectionStateJob?.cancel()
        connectionStateJob = childScope.launch {
            connection.state.collect { connState ->
                _state.update { current ->
                    val mode = current.workspaceMode as? WorkspaceMode.Live ?: return@update current
                    current.copy(workspaceMode = mode.copy(connectionState = connState))
                }
            }
        }
    }

    private suspend fun refreshLiveSnapshot(connection: OkHttpHubConnection) {
        if (activeLiveConnection !== connection) return
        val transport = activeChatTransport ?: return
        val machines = try {
            transport.machines()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        val sessions = try {
            transport.sessions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        val interactions = try {
            transport.interactions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        if (activeLiveConnection !== connection) return
        (activeMessageTransport as? HttpMessageTransport)?.onReady()
        val initialAssistant = sessions.firstOrNull { it.assistant }
        var newlySelectedAssistant: SessionKey? = null
        _state.update { current ->
            if (activeLiveConnection !== connection) return@update current
            if (current.selectedAssistantSessionKey == null && initialAssistant != null) {
                newlySelectedAssistant = initialAssistant.key
            }
            current.copy(
                machines = machines,
                sessions = sessions,
                selectedAssistantSessionKey = current.selectedAssistantSessionKey ?: initialAssistant?.key,
                pendingInteractions = interactions,
            )
        }
        val sessionsToSubscribe = synchronized(terminalGridsLock) {
            if (activeLiveConnection !== connection) return
            newlySelectedAssistant?.let { subscribedSessions += it }
            subscribedSessions.toList()
        }
        newlySelectedAssistant?.let(::loadSessionItems)
        // Re-subscribe all active Assistant/Agent sessions and open terminals across reconnects.
        sessionsToSubscribe.forEach { key ->
            if (activeLiveConnection !== connection) return
            sendSessionSubscribe(connection, key)
        }
        val terminalsToResubscribe = synchronized(terminalGridsLock) {
            if (activeLiveConnection !== connection) return
            activeTerminalSessions.toList()
        }
        val liveTerminal = activeTerminalTransport
        if (liveTerminal != null && activeLiveConnection === connection) {
            terminalsToResubscribe.forEach { key ->
                liveTerminal.subscribe(
                    key = key,
                    epoch = null,
                    after = 0,
                    size = TerminalSize(cols = 88, rows = 26),
                    takeover = false,
                )
            }
        }
    }

    private fun attachHubCollectors(connection: HubConnection) {
        eventCollectorJob?.cancel()
        val activeScope = hubCoroutineScope ?: scope
        eventCollectorJob = activeScope.launch {
            connection.events.collect { event ->
                when (event) {
                    is MachinesEvent -> _state.update { it.copy(machines = event.machines) }
                    is SessionsEvent -> _state.update { current ->
                        val others = current.sessions.filterNot { it.machineId == event.machineId }
                        current.copy(sessions = others + event.sessions)
                    }
                    is ItemsEvent -> _state.update { current ->
                        val key = SessionKey(event.machineId, event.sessionId)
                        val existing = current.itemsBySession[key].orEmpty()
                        val merged = (existing + event.items)
                            .associateBy { it.id }
                            .values
                            .sortedBy { it.seq }
                        current.copy(itemsBySession = current.itemsBySession + (key to merged))
                    }
                    is InteractionEvent -> _state.update { current ->
                        val others = current.pendingInteractions.filterNot { it.id == event.interaction.id }
                        current.copy(pendingInteractions = others + event.interaction)
                    }
                    is InteractionResolvedEvent -> _state.update { current ->
                        current.copy(pendingInteractions = current.pendingInteractions.filterNot { it.id == event.id })
                    }
                    is TerminalEvent -> applyTerminalEvent(event)
                    else -> Unit
                }
            }
        }
    }

    private fun teardownActiveHub(cancelPairing: Boolean = true) {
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
        activeDemoHub?.close()
        activeDemoHub = null
        activeLiveConnection?.close()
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
        val stored = SecureHubStore.load(context) ?: return
        connectLiveHub(
            hubId = stored.hubId,
            address = stored.address,
            token = stored.token,
            fingerprint = stored.fingerprint,
            deviceId = stored.deviceId,
            candidates = stored.candidates,
            systemOrigins = stored.systemOrigins,
        )
    }

    companion object {
        private const val MAX_TERMINAL_DIM = 1000
        val shared: SpatialAppController = SpatialAppController()
    }
}
