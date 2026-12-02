import Foundation
import PersonaWire
import SwiftUI
import Testing
import UIKit
@testable import Persona

/// Regression tests for New Agent default folder fallback and disabled-start reasons on Apple clients (#21342, Refs #21299).
@MainActor
@Suite(.serialized)
struct NewAgentDefaultFolderTests {
    private struct RenderedElement {
        var id: String
        var label: String
        var button: Bool
        var enabled: Bool
    }

    private func decodeMachine(id: String, name: String, online: Bool = true, home: String? = nil) throws -> Machine {
        let homeJSON = home.map { #","home":"\#($0)""# } ?? ""
        return try JSON.decoder.decode(Machine.self, from: Data("""
        {"id":"\(id)","name":"\(name)","kind":"local","online":\(online)\(homeJSON)}
        """.utf8))
    }

    private func decodeSession(
        machineID: String = "fresh",
        sessionID: String,
        cwd: String,
        assistant: Bool = false,
        archived: Bool? = nil,
        updatedAt: String? = nil,
        stateSince: String? = nil,
        startedAt: String? = nil,
        group: String = ""
    ) throws -> Session {
        var fields: [String] = [
            #""machine_id":"\#(machineID)""#,
            #""session_id":"\#(sessionID)""#,
            #""title":"Session \#(sessionID)""#,
            #""cwd":"\#(cwd.replacingOccurrences(of: "\\", with: "\\\\"))""#,
            #""status":"idle""#,
            #""state":"idle""#,
            #""assistant":\#(assistant)"#,
        ]
        if let archived { fields.append(#""archived":\#(archived)"#) }
        if let updatedAt { fields.append(#""updated_at":"\#(updatedAt)""#) }
        if let stateSince { fields.append(#""state_since":"\#(stateSince)""#) }
        if let startedAt { fields.append(#""started_at":"\#(startedAt)""#) }
        var session = try JSON.decoder.decode(Session.self, from: Data("{\(fields.joined(separator: ","))}".utf8))
        session.group = group
        return session
    }

    private func readyInput(
        hasMachine: Bool = true,
        machineOnline: Bool = true,
        hasPreset: Bool = false,
        hasMachinesShown: Bool = true,
        hasOnlineMachine: Bool = true,
        defaultsLoaded: Bool = true,
        loading: Bool = false,
        starting: Bool = false,
        cwd: String = "/home/alice",
        desktopScratch: Bool = false,
        launcher: String = "claude",
        unifiedModels: Bool = false,
        hasLaunchers: Bool = true,
        codexNeedsMessage: Bool = false,
        orchestratorProblem: String? = nil,
        attachmentsHold: String? = nil
    ) -> NewAgentStart.ReadinessInput {
        NewAgentStart.ReadinessInput(
            hasMachine: hasMachine,
            machineOnline: machineOnline,
            hasPreset: hasPreset,
            hasMachinesShown: hasMachinesShown,
            hasOnlineMachine: hasOnlineMachine,
            defaultsLoaded: defaultsLoaded,
            loading: loading,
            starting: starting,
            cwd: cwd,
            desktopScratch: desktopScratch,
            launcher: launcher,
            unifiedModels: unifiedModels,
            hasLaunchers: hasLaunchers,
            codexNeedsMessage: codexNeedsMessage,
            orchestratorProblem: orchestratorProblem,
            attachmentsHold: attachmentsHold
        )
    }

    private func renderNewChat(
        machine: Machine,
        dirsJSON: String,
        launchersJSON: String = #"{"launchers":[{"name":"claude"}]}"#,
        sessions: [Session] = [],
        savedCwd: String? = nil,
        appearance: ColorScheme = .light,
        shotName: String? = nil
    ) async throws -> [RenderedElement] {
        try automation(true)
        defer { try? automation(false) }

        let defaults = UserDefaults.standard
        let keys = [
            "newChat.machine",
            "cwd.\(machine.id)",
            "launcher.\(machine.id)",
            "mode.\(machine.id)",
            "effort.\(machine.id)",
        ]
        let previous = Dictionary(uniqueKeysWithValues: keys.map { ($0, defaults.object(forKey: $0)) })
        defer {
            for key in keys {
                if let value = previous[key] ?? nil {
                    defaults.set(value, forKey: key)
                } else {
                    defaults.removeObject(forKey: key)
                }
            }
        }
        for key in keys { defaults.removeObject(forKey: key) }
        defaults.set(machine.id, forKey: "newChat.machine")
        if let savedCwd {
            defaults.set(savedCwd, forKey: "cwd.\(machine.id)")
        }

        let hub = FakeHub()
        hub.on("GET", "/api/v1/machines/\(machine.id)/launchers", json: launchersJSON)
        hub.on("GET", "/api/v1/machines/\(machine.id)/dirs", json: dirsJSON)
        hub.on("GET", "/api/v1/workspaces", json: #"{"workspaces":[]}"#)

        let stateDir = FileManager.default.temporaryDirectory.appending(path: "new-agent-default-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: stateDir) }
        let model = AppModel(stateFolder: stateDir)
        model.forgetRestoredForTests()
        model.apiForTests = hub.client
        model.replaceMachines("", [machine])
        if !sessions.isEmpty {
            model.applySessions([machine.ref: sessions])
        }

        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        let root = NewChatView { _ in }
            .environment(model)
            .environment(\.colorScheme, appearance)
        window.rootViewController = UIHostingController(rootView: root)
        window.overrideUserInterfaceStyle = appearance == .dark ? .dark : .light
        window.backgroundColor = .systemBackground
        window.isHidden = false
        window.layoutIfNeeded()
        defer { window.isHidden = true }

        let startTitle = String(localized: "Start Chat")
        var elements = windowElements(in: window)
        for _ in 0..<50 {
            let dirsLoaded = !hub.sent("GET", "/api/v1/machines/\(machine.id)/dirs").isEmpty
            let launchersLoaded = !hub.sent("GET", "/api/v1/machines/\(machine.id)/launchers").isEmpty
            let hasStart = elements.contains { $0.traits.contains(.button) && $0.label == startTitle }
            let hasDirectory = elements.contains { $0.id == "newChat.directory" }
            if dirsLoaded && launchersLoaded && hasStart && hasDirectory {
                // Allow SwiftUI one settle cycle after loadMachine publishes state.
                try await Task.sleep(for: .milliseconds(150))
                window.layoutIfNeeded()
                elements = windowElements(in: window)
                break
            }
            try await Task.sleep(for: .milliseconds(100))
            window.layoutIfNeeded()
            elements = windowElements(in: window)
        }
        if let shotName {
            shot(window, shotName)
        }
        return elements.map {
            RenderedElement(
                id: $0.id,
                label: $0.label,
                button: $0.traits.contains(.button),
                enabled: !$0.traits.contains(.notEnabled)
            )
        }
    }

    private func windowElements(in window: UIWindow) -> [RuntimeCLI.Element] {
        RuntimeCLI.elements(matching: [:]).filter { RuntimeCLI.view(of: $0.object)?.window === window }
    }

    private func shot(_ window: UIWindow, _ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["PERSONA_SHOTS"] else { return }
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
        }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? image.pngData()?.write(to: URL(fileURLWithPath: dir + "/\(name).png"))
    }

    private func automation(_ on: Bool) throws {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(on ? 1 : 0)
    }

    // MARK: - Rendered NewChatView regression tests (failed before fix, pass after)

    @Test func newComputerWithoutRecentFoldersFallsBackToMachineHomeAndEnablesStart() async throws {
        let machine = try decodeMachine(id: "fresh", name: "Fresh Mac", home: "/home/alice")
        let scheme: ColorScheme = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] == "dark" ? .dark : .light
        let suffix = scheme == .dark ? "dark" : "light"
        let elements = try await renderNewChat(
            machine: machine,
            dirsJSON: #"{"path":"/home/alice","parent":"/home","entries":[],"recent":[]}"#,
            appearance: scheme,
            shotName: "new-agent-home-fallback-\(suffix)"
        )
        let directory = try #require(elements.first { $0.id == "newChat.directory" })
        #expect(directory.label.contains("alice"), "expected home folder name in directory row, got: \(directory.label)")
        let start = try #require(elements.first { $0.button && $0.label == String(localized: "Start Chat") })
        #expect(start.enabled, "Start Chat must be enabled when a fresh computer falls back to its home folder")
        #expect(!elements.contains { $0.id == "newChat.notReady" })
    }

    @Test func newComputerWithoutMachineHomeFallsBackToDirsPathAndEnablesStart() async throws {
        let machine = try decodeMachine(id: "fresh-no-home", name: "Fresh Box", home: nil)
        let elements = try await renderNewChat(
            machine: machine,
            dirsJSON: #"{"path":"/Users/alice","parent":"/Users","entries":[],"recent":[]}"#
        )
        let directory = try #require(elements.first { $0.id == "newChat.directory" })
        #expect(directory.label.contains("alice"), "expected /dirs path name in directory row, got: \(directory.label)")
        let start = try #require(elements.first { $0.button && $0.label == String(localized: "Start Chat") })
        #expect(start.enabled, "Start Chat must be enabled when falling back to /dirs home path")
        #expect(!elements.contains { $0.id == "newChat.notReady" })
    }

    @Test func newComputerWithNoUsableFolderExplainsWhyStartIsDisabled() async throws {
        let machine = try decodeMachine(id: "fresh-empty", name: "Empty Box", home: nil)
        let scheme: ColorScheme = ProcessInfo.processInfo.environment["PERSONA_SHOTS_APPEARANCE"] == "dark" ? .dark : .light
        let suffix = scheme == .dark ? "dark" : "light"
        let elements = try await renderNewChat(
            machine: machine,
            dirsJSON: #"{"path":"","entries":[],"recent":[]}"#,
            appearance: scheme,
            shotName: "new-agent-no-folder-blocked-\(suffix)"
        )
        let start = try #require(elements.first { $0.button && $0.label == String(localized: "Start Chat") })
        #expect(!start.enabled, "Start Chat must stay disabled when no directory can be resolved")
        let reason = try #require(elements.first { $0.id == "newChat.notReady" },
                                  "notReadyReason must explain why Start Chat is disabled")
        #expect(reason.label.contains(String(localized: "Choose a directory first")), "got reason: \(reason.label)")
    }

    @Test func newComputerSkipsInvalidAndScratchEntriesAndBlankSavedFolder() async throws {
        let machine = try decodeMachine(id: "fresh-scratch", name: "Fresh Mac", home: "/home/alice")
        let elements = try await renderNewChat(
            machine: machine,
            dirsJSON: """
            {"path":"/home/alice","parent":"/home","entries":[],"recent":[
                {"path":"relative-dir","name":"rel"},
                {"path":"~/code","name":"tilde"},
                {"path":"/Users/alice/Documents/Codex/2026-11-12/temp","name":"temp"}
            ]}
            """,
            savedCwd: ""
        )
        let directory = try #require(elements.first { $0.id == "newChat.directory" })
        #expect(directory.label.contains("alice"), "expected fallback to home folder, got: \(directory.label)")
        let start = try #require(elements.first { $0.button && $0.label == String(localized: "Start Chat") })
        #expect(start.enabled)
        #expect(!elements.contains { $0.id == "newChat.notReady" })
    }

    @Test func newComputerUsesSessionHistoryBeforeHomeWhenRecentIsEmpty() async throws {
        let machine = try decodeMachine(id: "fresh-sessions", name: "Fresh Mac", home: "/home/alice")
        let sessions = [
            try decodeSession(machineID: "fresh-sessions", sessionID: "a1", cwd: "/home/alice/.persona/assistant", assistant: true, updatedAt: "2026-12-02T12:00:00Z"),
            try decodeSession(machineID: "fresh-sessions", sessionID: "s1", cwd: "/home/alice/code/older", updatedAt: "2026-12-01T08:00:00Z"),
            try decodeSession(machineID: "fresh-sessions", sessionID: "s2", cwd: "/home/alice/code/newest", updatedAt: "2026-12-02T10:00:00Z"),
        ]
        let elements = try await renderNewChat(
            machine: machine,
            dirsJSON: #"{"path":"/home/alice","parent":"/home","entries":[],"recent":[]}"#,
            sessions: sessions
        )
        let directory = try #require(elements.first { $0.id == "newChat.directory" })
        #expect(directory.label.contains("newest"), "expected newest session folder, got: \(directory.label)")
        let start = try #require(elements.first { $0.button && $0.label == String(localized: "Start Chat") })
        #expect(start.enabled)
    }

    // MARK: - Pure default-folder resolution tests

    @Test func validAbsoluteFolderAcceptsPosixWindowsAndUncAndRejectsInvalid() {
        #expect(NewAgentStart.validAbsoluteFolder(" /home/me/code ") == "/home/me/code")
        #expect(NewAgentStart.validAbsoluteFolder("/") == "/")
        #expect(NewAgentStart.validAbsoluteFolder(#"C:\Users\me"#) == #"C:\Users\me"#)
        #expect(NewAgentStart.validAbsoluteFolder(#"C:\"#) == #"C:\"#)
        #expect(NewAgentStart.validAbsoluteFolder("D:/work/app") == "D:/work/app")
        #expect(NewAgentStart.validAbsoluteFolder(#"\\server\share\repo"#) == #"\\server\share\repo"#)
        #expect(NewAgentStart.validAbsoluteFolder("//server/share") == "//server/share")

        #expect(NewAgentStart.validAbsoluteFolder(nil) == nil)
        #expect(NewAgentStart.validAbsoluteFolder("") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("   ") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("sample-project") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("~") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("~/code") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("C:") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("C:relative") == nil)
        #expect(NewAgentStart.validAbsoluteFolder(#"\\"#) == nil)
        #expect(NewAgentStart.validAbsoluteFolder(#"\\server"#) == nil)
        #expect(NewAgentStart.validAbsoluteFolder(#"\\server\"#) == nil)
        #expect(NewAgentStart.validAbsoluteFolder("//./share") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("//server/..") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("///") == nil)
        #expect(NewAgentStart.validAbsoluteFolder("/home/me\0/bad") == nil)
    }

    @Test func codexScratchFoldersAreSkippedOnPosixAndWindows() {
        #expect(NewAgentStart.isCodexScratchFolder("/Users/me/Documents/Codex/2026-11-12/temp"))
        #expect(NewAgentStart.isCodexScratchFolder("/Users/me/Documents/Codex/2026-11-12/temp/."))
        #expect(NewAgentStart.isCodexScratchFolder(#"C:\Users\me\Documents\Codex\2026-11-12\temp"#))
        #expect(NewAgentStart.isCodexScratchFolder(#"C:\Users\me\documents\codex\2026-11-12\temp"#))
        #expect(!NewAgentStart.isCodexScratchFolder("/Users/me/Documents/Codex/notes/project"))
        #expect(!NewAgentStart.isCodexScratchFolder("/Users/me/code/persona"))
    }

    @Test func recentDirFolderPrefersPrimaryOverWorktreesAndSkipsInvalidAndScratch() {
        let picked = NewAgentStart.recentDirFolder([
            RecentDir(path: "relative-dir", name: "rel"),
            RecentDir(path: "~/code", name: "tilde"),
            RecentDir(path: "/Users/me/Documents/Codex/2026-11-12/temp", name: "temp"),
            RecentDir(path: "/srv/app_worktrees/feat-1", name: "feat-1"),
            RecentDir(path: "/srv/work/project", name: "project"),
        ])
        #expect(picked == "/srv/work/project")

        // Falls back to a worktree when only worktrees exist.
        let worktreeOnly = NewAgentStart.recentDirFolder([
            RecentDir(path: "/srv/app_worktrees/feat-1", name: "feat-1"),
        ])
        #expect(worktreeOnly == "/srv/app_worktrees/feat-1")

        #expect(NewAgentStart.isWorktreePath("/srv/app_worktrees/feat-1"))
        #expect(NewAgentStart.isWorktreePath("/srv/app-worktrees/feat-1"))
        #expect(NewAgentStart.isWorktreePath("/srv/.worktrees/feat-1"))
        #expect(NewAgentStart.isWorktreePath("/srv/worktrees/feat-1"))
        #expect(!NewAgentStart.isWorktreePath("/srv/_worktrees/feat-1"))
        #expect(!NewAgentStart.isWorktreePath("/srv/work/project"))
    }

    @Test func recentSessionFolderPicksNewestNonAssistantPrimaryDirectoryForTargetMachine() throws {
        let target = MachineRef(id: "pc")
        let picked = NewAgentStart.recentSessionFolder([
            try decodeSession(machineID: "other", sessionID: "o", cwd: "/other/repo", updatedAt: "2026-12-02T12:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "other-group", cwd: "/other-group/repo", updatedAt: "2026-12-02T12:00:00Z", group: "hub-b"),
            try decodeSession(machineID: "pc", sessionID: "a", cwd: "/home/me/.persona/assistant", assistant: true, updatedAt: "2026-12-02T12:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "arch", cwd: "/home/me/archived", archived: true, updatedAt: "2026-12-02T12:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "scratch", cwd: "/Users/me/Documents/Codex/2026-11-12/temp", updatedAt: "2026-12-02T12:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "wt", cwd: "/home/me/app_worktrees/wt1", updatedAt: "2026-12-02T11:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "old", cwd: "/home/me/old-app", updatedAt: "2026-12-01T08:00:00Z"),
            try decodeSession(machineID: "pc", sessionID: "new", cwd: "/home/me/new-app", updatedAt: "2026-12-02T09:00:00Z"),
        ], machine: target)
        #expect(picked == "/home/me/new-app")
    }

    @Test func defaultFolderFollowsRememberedThenRecentThenSessionsThenHomeThenDirsPath() throws {
        let ref = MachineRef(id: "fresh")
        let session = try decodeSession(machineID: "fresh", sessionID: "s1", cwd: "/home/me/from-session", updatedAt: "2026-12-02T09:00:00Z")
        let recent = [RecentDir(path: "/home/me/from-recent", name: "from-recent")]

        // 1. Valid remembered folder wins.
        #expect(NewAgentStart.defaultFolder(
            saved: "/home/me/saved", recent: recent, sessions: [session],
            machine: ref, machineHome: "/home/me", dirsPath: "/dirs/home"
        ) == "/home/me/saved")

        // 2. Invalid/blank/scratch remembered folder falls through to recent.
        for badSaved in [nil, "", "   ", "relative", "~/code", "/Users/me/Documents/Codex/2026-11-12/temp"] {
            #expect(NewAgentStart.defaultFolder(
                saved: badSaved, recent: recent, sessions: [session],
                machine: ref, machineHome: "/home/me", dirsPath: "/dirs/home"
            ) == "/home/me/from-recent")
        }

        // 3. No usable recent -> falls through to session history.
        #expect(NewAgentStart.defaultFolder(
            saved: nil, recent: [RecentDir(path: "relative", name: "rel")], sessions: [session],
            machine: ref, machineHome: "/home/me", dirsPath: "/dirs/home"
        ) == "/home/me/from-session")

        // 4. Brand-new computer (no recent, no sessions) -> Machine.home.
        #expect(NewAgentStart.defaultFolder(
            saved: nil, recent: [], sessions: [],
            machine: ref, machineHome: "/home/me", dirsPath: "/dirs/home"
        ) == "/home/me")

        // 5. Missing/invalid Machine.home -> dirs.path.
        #expect(NewAgentStart.defaultFolder(
            saved: nil, recent: [], sessions: [],
            machine: ref, machineHome: nil, dirsPath: "/Users/alice"
        ) == "/Users/alice")
        #expect(NewAgentStart.defaultFolder(
            saved: nil, recent: [], sessions: [],
            machine: ref, machineHome: "not-absolute", dirsPath: #"C:\Users\alice"#
        ) == #"C:\Users\alice"#)

        // 6. No usable folder anywhere -> "".
        #expect(NewAgentStart.defaultFolder(
            saved: "", recent: [RecentDir(path: "/Users/me/Documents/Codex/2026-11-12/temp", name: "temp")], sessions: [],
            machine: ref, machineHome: "", dirsPath: "relative"
        ) == "")
    }

    // MARK: - Readiness & notReadyReason coverage

    @Test func readinessAndNotReadyReasonCoverEveryDisabledCondition() {
        // Ready states have no blocking reason.
        #expect(NewAgentStart.isReady(readyInput()))
        #expect(NewAgentStart.notReadyReason(readyInput()) == nil)
        #expect(NewAgentStart.isReady(readyInput(cwd: "", desktopScratch: true)))
        #expect(NewAgentStart.notReadyReason(readyInput(cwd: "", desktopScratch: true)) == nil)
        #expect(NewAgentStart.isReady(readyInput(launcher: "", unifiedModels: true)))

        // Transient loading / starting suppress notReadyReason.
        #expect(NewAgentStart.notReadyReason(readyInput(loading: true, cwd: "")) == nil)
        #expect(NewAgentStart.notReadyReason(readyInput(starting: true, cwd: "")) == nil)

        // Every non-transient disabled condition gives a concrete localized reason.
        #expect(NewAgentStart.notReadyReason(readyInput(hasMachine: false, hasPreset: true)) == String(localized: "Can't find the computer this space is on"))
        #expect(NewAgentStart.notReadyReason(readyInput(hasMachine: false, hasMachinesShown: false)) == String(localized: "No computers available yet"))
        #expect(NewAgentStart.notReadyReason(readyInput(hasMachine: false, hasMachinesShown: true)) == String(localized: "Choose a computer first"))
        #expect(NewAgentStart.notReadyReason(readyInput(machineOnline: false, hasOnlineMachine: false)) == String(localized: "This computer is offline"))
        #expect(NewAgentStart.notReadyReason(readyInput(machineOnline: false, hasOnlineMachine: true)) == String(localized: "This computer is offline. Choose one that's online."))

        // Empty or whitespace cwd without desktopScratch -> explicit folder reason.
        #expect(!NewAgentStart.isReady(readyInput(cwd: "")))
        #expect(NewAgentStart.notReadyReason(readyInput(cwd: "")) == String(localized: "Choose a directory first"))
        #expect(!NewAgentStart.isReady(readyInput(cwd: "   ")))
        #expect(NewAgentStart.notReadyReason(readyInput(cwd: "   ")) == String(localized: "Choose a directory first"))

        // Launcher, Codex prompt, orchestrator, and attachment blockers.
        #expect(NewAgentStart.notReadyReason(readyInput(launcher: "", hasLaunchers: false)) == String(localized: "This computer has no launchers"))
        #expect(NewAgentStart.notReadyReason(readyInput(launcher: "", hasLaunchers: true)) == String(localized: "Choose a launcher first"))
        #expect(NewAgentStart.notReadyReason(readyInput(codexNeedsMessage: true)) == String(localized: "Codex needs a first message"))
        #expect(NewAgentStart.notReadyReason(readyInput(orchestratorProblem: "Invalid role")) == "Invalid role")
        #expect(NewAgentStart.notReadyReason(readyInput(attachmentsHold: "Still uploading")) == "Still uploading")
    }
}
