package persona.spacepro

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalEvent
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.remote.RfbProtocol
import persona.spacepro.state.OptimisticMessage
import persona.spacepro.state.OptimisticStatus
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.SubwindowTab
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.projectTranscriptRows
import persona.spacepro.ui.SpatialTokens
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.security.MessageDigest
import java.util.Base64

class SpaceProCoreLogicTest {
    @Test
    fun localeResolverMatchesFirstPreferredLanguageOnly() {
        assertEquals("zh-Hans", SpatialLocale.resolveSystemTag("zh-TW"))
        assertEquals("zh-Hans", SpatialLocale.resolveSystemTag("zh_HK"))
        assertEquals("ja", SpatialLocale.resolveSystemTag("ja-JP"))
        assertEquals("en", SpatialLocale.resolveSystemTag("fr-FR"))
        assertEquals("en", SpatialLocale.resolveSystemTag(null))
        assertEquals("ja", SpatialLocale.resolveEffectiveTag("ja", "zh-CN"))
        assertEquals("zh-Hans", SpatialLocale.resolveEffectiveTag("", "zh-Hant"))
    }

    @Test
    fun pairingParserHandlesQrLinksTlsUpgradeSystemOriginsAndRejectsPublicCleartextHttp() {
        val lanAltHost = listOf(192, 168, 1, 10).joinToString(".")
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        val validPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest("test-hub-spki".toByteArray()))

        // HTTP LAN primary + fp + tls port upgrades to HTTPS on the TLS port first via HubPairingClient.addresses.
        val lanTlsQr = "persona://pair?url=http%3A%2F%2F$lanHost%3A18660&token=tok_demo_123&hub=hub1&fp=$validPin&tls=18661"
        val parsedLanTls = PairingInputParser.parse(lanTlsQr)
        assertNotNull(parsedLanTls)
        assertEquals("https://$lanHost:18661", parsedLanTls!!.url)
        assertEquals(18661, parsedLanTls.tlsPort)
        assertEquals(listOf("http://$lanHost:18660"), parsedLanTls.alternates)
        assertTrue(parsedLanTls.systemOrigins.isEmpty())

        // Reverse-proxied HTTPS hostname + fp + tls port records systemOrigins for public-CA trust.
        val proxyQr = "persona://pair?url=https%3A%2F%2Fhub.example.com&token=tok_demo_123&hub=hub1&fp=$validPin&tls=18661&alt=http%3A%2F%2F$lanAltHost%3A18660"
        val parsed = PairingInputParser.parse(proxyQr)
        assertNotNull(parsed)
        assertEquals("https://hub.example.com:18661", parsed!!.url)
        assertEquals("tok_demo_123", parsed.token)
        assertEquals("hub1", parsed.hubId)
        assertEquals(validPin, parsed.fingerprint)
        assertTrue("https://hub.example.com" in parsed.alternates)
        assertTrue("http://$lanAltHost:18660" in parsed.alternates)
        assertEquals(setOf("hub.example.com:443"), parsed.systemOrigins)

        val lan = PairingInputParser.parse("http://$lanHost:18660", "manual-tok")
        assertNotNull(lan)
        assertEquals("http://$lanHost:18660", lan!!.url)

        assertNull(PairingInputParser.parse("http://public.example.com:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$lanHost.attacker.com:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://127.0.0.1.nip.io:18660", "manual-tok"))
        // Leading-zero IPv4 octets are parsed as octal by Chromium/WHATWG URL and must be rejected.
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val octalRfc1918 = listOf("172", "016", "0", "1").joinToString(".")
        val octalCgnat = listOf("100", "077", "0", "1").joinToString(".")
        val octalLan = listOf("192", "168", "01", "50").joinToString(".")
        assertNull(PairingInputParser.parse("http://$octalTen:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalRfc1918:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalCgnat:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://$octalLan:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[::ffff:$octalTen]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("https://192.0.2.010:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://$octalTen:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://[::ffff:192.0.2.010]:18661", "manual-tok"))
        assertNull(PairingInputParser.parse("https://[::ffff:$octalTen]:18661", "manual-tok"))
        assertNotNull(PairingInputParser.parse("https://192.0.2.9:18661", "manual-tok"))
        assertNotNull(PairingInputParser.parse("https://[::ffff:192.0.2.9]:18661", "manual-tok"))
        assertNotNull(PairingInputParser.parse("http://[fd00::1]:18660", "manual-tok"))
        assertNotNull(PairingInputParser.parse("http://[fe80::1]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("http://[2001:db8::1]:18660", "manual-tok"))
        assertNull(PairingInputParser.parse("https://hub.example.com", ""))
    }

    @Test
    fun rfbProtocolBuildsHubUrlAndParsesHandshakeAndPackets() {
        val url = RfbProtocol.buildHubScreenUrl(
            hubBaseUrl = "https://hub.example.com/",
            machineId = "mac-1",
            machineName = "Studio Mac",
            token = "secret+token",
        )
        assertTrue(url.startsWith("https://hub.example.com/screen/mac-1#"))
        assertTrue(url.contains("&embed=1"))
        assertFalse(url.contains("embedded="))
        assertFalse(url.contains("view_only="))
        assertTrue(!url.substringBefore('#').contains("secret"))

        val fakeSpki = "spki-public-key-bytes-for-test".toByteArray()
        val expectedPin = Base64.getUrlEncoder().withoutPadding()
            .encodeToString(MessageDigest.getInstance("SHA-256").digest(fakeSpki))
        assertTrue(RfbProtocol.matchesSpkiFingerprint(fakeSpki, expectedPin))
        assertFalse(RfbProtocol.matchesSpkiFingerprint("other-key".toByteArray(), expectedPin))
        assertFalse(RfbProtocol.matchesSpkiFingerprint(fakeSpki, null))
        assertFalse(RfbProtocol.matchesSpkiFingerprint(fakeSpki, "not-a-valid-pin"))

        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("https://hub.example.com"))
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("http://$lanHost:18660"))
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("http://127.0.0.1:18660"))
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("http://[fd00::1]:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://public.example.com:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://$lanHost.attacker.com:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://127.0.0.1.nip.io:18660"))
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val octalRfc1918 = listOf("172", "016", "0", "1").joinToString(".")
        val octalCgnat = listOf("100", "077", "0", "1").joinToString(".")
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://$octalTen:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://$octalRfc1918:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://$octalCgnat:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("http://[::ffff:$octalTen]:18660"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("https://192.0.2.010:18661"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("https://$octalTen:18661"))
        assertFalse(RfbProtocol.isAllowedHubScreenUrl("https://[::ffff:192.0.2.010]:18661"))
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("https://192.0.2.9:18661"))
        assertTrue(RfbProtocol.isAllowedHubScreenUrl("https://[::ffff:192.0.2.9]:18661"))
        assertTrue(RfbProtocol.isSameHubOrigin("https://hub.example.com/screen/m1", "https://hub.example.com:443"))
        assertTrue(
            RfbProtocol.isSameHubOrigin(
                "https://[2001:0db8:0000:0000:0000:0000:0000:0001]:443/screen/m1",
                "https://[2001:db8::1]",
            ),
        )
        assertFalse(RfbProtocol.isSameHubOrigin("https://evil.example.com/screen/m1", "https://hub.example.com"))
        assertFalse(RfbProtocol.isSameHubOrigin("http://hub.example.com/screen/m1", "https://hub.example.com"))

        assertEquals(RfbProtocol.VncAddress("192.0.2.9", 5900), RfbProtocol.parseVncAddress("192.0.2.9"))
        assertEquals(RfbProtocol.VncAddress("192.0.2.9", 5901), RfbProtocol.parseVncAddress("vnc://192.0.2.9:5901"))
        assertEquals(RfbProtocol.VncAddress("::1", 5902), RfbProtocol.parseVncAddress("[::1]:5902"))
        assertNull(RfbProtocol.parseVncAddress("host:99999"))

        assertEquals(RfbProtocol.RfbVersion(3, 8), RfbProtocol.parseVersionBanner("RFB 003.008\n"))
        assertEquals(RfbProtocol.SECURITY_VNC_AUTH, RfbProtocol.selectSecurityType(listOf(30, 2)))

        val nameBytes = "Studio".toByteArray()
        val initBuf = ByteBuffer.allocate(24 + nameBytes.size).order(ByteOrder.BIG_ENDIAN).apply {
            putShort(1920)
            putShort(1080)
            put(32)
            put(24)
            position(20)
            putInt(nameBytes.size)
            put(nameBytes)
        }.array()
        val header = RfbProtocol.parseServerInit(initBuf)
        assertNotNull(header)
        assertEquals(1920, header!!.width)
        assertEquals(1080, header.height)
        assertEquals("Studio", header.desktopName)

        val updateReq = RfbProtocol.buildFramebufferUpdateRequest(true, 0, 0, 1280, 720)
        assertEquals(10, updateReq.size)
        assertEquals(3.toByte(), updateReq[0])
        assertEquals(6, RfbProtocol.buildPointerEvent(1, 100, 200).size)
        assertEquals(8, RfbProtocol.buildKeyEvent(true, 0xFF0D).size)
    }

    @Test
    fun transcriptProjectionCollapsesToolsByDefaultAndDeduplicatesEchoedOptimisticMessages() {
        val items = listOf(
            Item(id = "u1", seq = 1, role = "user", kind = "text", text = "Check build", clientMsgId = "cid-1"),
            Item(id = "t1", seq = 2, role = "assistant", kind = "thinking", text = "Planning"),
            Item(id = "t2", seq = 3, role = "assistant", kind = "tool_use", toolName = "Bash", text = "gradle test"),
            Item(id = "t3", seq = 4, role = "assistant", kind = "tool_result", toolName = "Bash", text = "OK"),
            Item(id = "a1", seq = 5, role = "assistant", kind = "text", text = "All tests passed."),
        )
        val optimistic = listOf(
            OptimisticMessage("cid-1", "Check build", OptimisticStatus.Delivered),
            OptimisticMessage("cid-2", "Ship it", OptimisticStatus.Processing),
        )
        val rows = projectTranscriptRows(items, optimistic)
        assertEquals(4, rows.size)
        assertTrue(rows[0] is TranscriptRow.MessageRow)
        val toolGroup = rows[1] as TranscriptRow.ToolGroupRow
        assertEquals(3, toolGroup.steps.size)
        assertEquals("All tests passed.", (rows[2] as TranscriptRow.MessageRow).text)
        val pendingRow = rows[3] as TranscriptRow.MessageRow
        assertEquals("Ship it", pendingRow.text)
        assertEquals(OptimisticStatus.Processing, pendingRow.optimisticStatus)
    }

    @Test
    fun needsYouOrderingSortsOldestFirstAndExcludesMirrorsAndSupervisorHeld() {
        val state = SpatialUiState(
            pendingInteractions = listOf(
                Interaction(id = "newer", kind = "permission", createdAt = "2026-12-03T02:10:00Z"),
                Interaction(id = "mirror", kind = "permission", createdAt = "2026-12-03T02:01:00Z", mirrorOf = "older"),
                Interaction(id = "held", kind = "permission", createdAt = "2026-12-03T02:02:00Z", delegating = true),
                Interaction(id = "older", kind = "plan", createdAt = "2026-12-03T02:05:00Z"),
            ),
        )
        assertEquals(2, state.needsYouCount)
        assertEquals(listOf("older", "newer"), state.actionableInteractions.map { it.id })
    }

    @Test
    fun picoOsHooksExposeOnlySafeNavigationAndLocalDemoFunctions() {
        val ids = PicoOsHooks.declaredFunctions.map { it.id }
        assertTrue("persona.open_assistant" in ids)
        assertTrue("persona.open_agent_window" in ids)
        assertTrue("persona.open_remote_screen" in ids)
        assertTrue("persona.start_qr_pairing" in ids)
        assertTrue(PicoOsHooks.declaredFunctions.all { it.safetyTier in setOf("navigation", "local_demo") })
    }

    @Test
    fun spatialErgonomicsTokensSatisfyVisionOsAndPicoOs6Minimums() {
        assertTrue(SpatialTokens.HitMin.value >= 60f)
        assertTrue(SpatialTokens.GapMin.value >= 16f)
        assertTrue(SpatialTokens.DestructiveGap.value >= 24f)
        assertTrue(SpatialTokens.BodyFontSize.value >= 17f)
        assertTrue(SpatialTokens.MetaFontSize.value >= 14f)
        assertEquals(SpatialTokens.WindowRadius.value - SpatialTokens.CardInset.value, SpatialTokens.CardRadius.value)
    }

    @Test
    fun liveTerminalEventsUpdateScrollbackSnapshotClampBoundsAndHandleStreamEnd() {
        val controller = SpatialAppController()
        val key = SessionKey("mac-1", "sess-live")
        val payload = Base64.getEncoder().encodeToString("$ echo ready\r\nready\r\n".toByteArray())
        controller.applyTerminalEvent(
            TerminalEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                full = true,
                cols = 999_999,
                rows = 999_999,
                data = payload,
            ),
        )
        val liveSnap = controller.state.value.terminalSnapshots[key]
        assertNotNull(liveSnap)
        assertTrue(liveSnap!!.isLive)
        assertEquals(1000, liveSnap.cols)
        assertEquals(1000, liveSnap.rows)
        assertTrue(liveSnap.lines.any { it.contains("ready") })

        controller.applyTerminalEvent(
            TerminalEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                error = "stream closed",
            ),
        )
        val endedSnap = controller.state.value.terminalSnapshots[key]
        assertNotNull(endedSnap)
        assertFalse(endedSnap!!.isLive)
        assertEquals("stream closed", controller.state.value.bannerNotice)
    }

    @Test
    fun remoteScreenTargetsIsolateMachinesIndependently() {
        val targetA = RemoteScreenTarget(machineId = "mac-a", machineName = "Studio A", viewOnly = true)
        val targetB = RemoteScreenTarget(machineId = "mac-b", machineName = "Studio B", viewOnly = false)
        val state = SpatialUiState(
            remoteScreenTargets = mapOf("mac-a" to targetA, "mac-b" to targetB),
            activeRemoteScreenMachineId = "mac-b",
        )
        assertEquals("mac-b", state.remoteScreenTarget?.machineId)
        assertEquals(true, state.remoteScreenTargets["mac-a"]?.viewOnly)
        assertEquals(false, state.remoteScreenTargets["mac-b"]?.viewOnly)
    }

    @Test
    fun needsYouTransitionsAndResolutionUnsubscribeTerminalsAndDepartedSessions() {
        val controller = SpatialAppController()
        val sessionA = SessionKey("mac-1", "agent-a")
        val sessionB = SessionKey("mac-1", "agent-b")
        val interactionA = Interaction(
            id = "int-a",
            machineId = sessionA.machineId,
            sessionId = sessionA.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:00:00Z",
        )
        val interactionB = Interaction(
            id = "int-b",
            machineId = sessionB.machineId,
            sessionId = sessionB.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:05:00Z",
        )
        controller.seedTestStateForTest(
            state = SpatialUiState(
                selectedAgentSessionKey = sessionA,
                subwindowMode = SubwindowMode.AgentInspector(sessionA, SubwindowTab.Terminal),
                pendingInteractions = listOf(interactionA, interactionB),
            ),
            subscribed = setOf(sessionA),
            activeTerminals = setOf(sessionA),
        )

        // Switching AgentInspector(sessionA) -> NeedsYouReviewer on the same sessionA must drop the terminal stream.
        controller.reviewNextNeedsYou()
        assertEquals(SubwindowMode.NeedsYouReviewer("int-a"), controller.state.value.subwindowMode)
        assertFalse(sessionA in controller.activeTerminalSessionsSnapshot())
        assertTrue(sessionA in controller.subscribedSessionsSnapshot())

        // Resolving int-a advances reviewer to int-b on sessionB and unsubscribes departed sessionA.
        controller.applyInteractionResolvedForTest("int-a")
        assertEquals(SubwindowMode.NeedsYouReviewer("int-b"), controller.state.value.subwindowMode)
        assertFalse(sessionA in controller.subscribedSessionsSnapshot())
        assertFalse(sessionA in controller.activeTerminalSessionsSnapshot())
        assertTrue(sessionB in controller.subscribedSessionsSnapshot())

        // Resolving the final interaction clears reviewer to null and unsubscribes sessionB cleanly.
        controller.applyInteractionResolvedForTest("int-b")
        assertEquals(SubwindowMode.NeedsYouReviewer(null), controller.state.value.subwindowMode)
        assertTrue(controller.subscribedSessionsSnapshot().isEmpty())
        assertTrue(controller.activeTerminalSessionsSnapshot().isEmpty())

        // Teardown via exitDemo bumps lifecycleGen monotonically.
        val beforeGen = controller.currentLifecycleGenForTest()
        controller.exitDemo()
        assertTrue(controller.currentLifecycleGenForTest() > beforeGen)
    }

    @Test
    fun failedInteractionsFetchPreservesReviewerWhileSuccessfulEmptyClearsAndHardeningHelpersHold() {
        val controller = SpatialAppController()
        val sessionA = SessionKey("mac-1", "agent-a")
        val interactionA = Interaction(
            id = "int-a",
            machineId = sessionA.machineId,
            sessionId = sessionA.sessionId,
            kind = "permission",
            createdAt = "2026-12-03T02:00:00Z",
        )
        controller.seedTestStateForTest(
            state = SpatialUiState(
                selectedAgentSessionKey = sessionA,
                subwindowMode = SubwindowMode.NeedsYouReviewer("int-a"),
                pendingInteractions = listOf(interactionA),
            ),
            subscribed = setOf(sessionA),
            activeTerminals = emptySet(),
        )

        // Failed interactions() fetch (null) must NOT clear NeedsYouReviewer or drop its subscription.
        controller.reconcileLiveSnapshotForTest(machines = null, sessions = null, interactions = null)
        assertEquals(SubwindowMode.NeedsYouReviewer("int-a"), controller.state.value.subwindowMode)
        assertEquals(1, controller.state.value.pendingInteractions.size)
        assertTrue(sessionA in controller.subscribedSessionsSnapshot())

        // Successful empty interactions() fetch clears stale NeedsYouReviewer and prunes its subscription.
        controller.reconcileLiveSnapshotForTest(machines = null, sessions = null, interactions = emptyList())
        assertEquals(SubwindowMode.NeedsYouReviewer(null), controller.state.value.subwindowMode)
        assertTrue(controller.state.value.pendingInteractions.isEmpty())
        assertFalse(sessionA in controller.subscribedSessionsSnapshot())

        // Merging slow HTTP snapshot with newer WS items preserves both sorted by seq.
        val wsNewer = listOf(
            Item(id = "i2", seq = 2, role = "assistant", kind = "text", text = "live ws"),
            Item(id = "i3", seq = 3, role = "assistant", kind = "text", text = "newest ws"),
        )
        val httpOlder = listOf(
            Item(id = "i1", seq = 1, role = "user", kind = "text", text = "first"),
            Item(id = "i2", seq = 2, role = "assistant", kind = "text", text = "live ws"),
        )
        val merged = SpatialAppController.mergeSessionItems(wsNewer, httpOlder)
        assertEquals(listOf("i1", "i2", "i3"), merged.map { it.id })

        // Stored/hub endpoint filter drops public cleartext & octal IPv4 while keeping HTTPS + LAN HTTP.
        val lanHost = listOf(192, 168, 1, 50).joinToString(".")
        val octalTen = listOf("010", "0", "0", "1").joinToString(".")
        val filtered = SpatialAppController.filterAllowedHubUrls(
            address = "http://public.example.com:18660",
            candidates = listOf(
                "http://$octalTen:18660",
                "https://192.0.2.010:18661",
                "https://hub.example.com:18661",
                "http://$lanHost:18660",
            ),
        )
        assertEquals(listOf("https://hub.example.com:18661", "http://$lanHost:18660"), filtered)
    }
}
