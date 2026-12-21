import AppKit
import Combine
import SwiftUI

// MARK: - Login Item Manager (macOS LaunchAgent)
struct LoginItemManager {
    static let plistLabel = "app.awake.launcher"

    static var plistURL: URL {
        let libraryDir = FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/LaunchAgents")
        return libraryDir.appendingPathComponent("\(plistLabel).plist")
    }

    static var isEnabled: Bool {
        FileManager.default.fileExists(atPath: plistURL.path)
    }

    static func isLoadedInLaunchctl() -> Bool {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/launchctl")
        process.arguments = ["list", plistLabel]
        let pipe = Pipe()
        process.standardOutput = pipe
        process.standardError = pipe
        try? process.run()
        process.waitUntilExit()
        return process.terminationStatus == 0
    }

    enum LoginItemError: LocalizedError {
        case fileWriteFailed(String)
        case launchctlFailed(action: String, status: Int32, message: String)
        case fileRemoveFailed(String)

        var errorDescription: String? {
            switch self {
            case .fileWriteFailed(let reason):
                return "Failed to write LaunchAgent plist: \(reason)"
            case .launchctlFailed(let action, let status, let message):
                let detail = message.isEmpty ? "" : " (\(message))"
                return "launchctl \(action) failed with exit code \(status)\(detail)"
            case .fileRemoveFailed(let reason):
                return "Failed to remove LaunchAgent plist: \(reason)"
            }
        }
    }

    @discardableResult
    static func setEnabled(_ enabled: Bool) -> Result<Void, LoginItemError> {
        let url = plistURL
        let dir = url.deletingLastPathComponent()

        if enabled {
            do {
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            } catch {
                return .failure(.fileWriteFailed(error.localizedDescription))
            }

            let home = FileManager.default.homeDirectoryForCurrentUser.path
            let candidates = [
                "/Applications/Awake.app/Contents/MacOS/Awake",
                "\(home)/Applications/Awake.app/Contents/MacOS/Awake",
                Bundle.main.executablePath
            ].compactMap { $0 }
            let executablePath = candidates.first(where: { FileManager.default.isExecutableFile(atPath: $0) }) ?? (Bundle.main.executablePath ?? "/Applications/Awake.app/Contents/MacOS/Awake")

            let plistDict: [String: Any] = [
                "Label": plistLabel,
                "ProgramArguments": [executablePath],
                "RunAtLoad": true,
                "ProcessType": "Interactive"
            ]
            do {
                let data = try PropertyListSerialization.data(fromPropertyList: plistDict, format: .xml, options: 0)
                try data.write(to: url, options: .atomic)
            } catch {
                return .failure(.fileWriteFailed(error.localizedDescription))
            }

            // Unload previous instance if any (ignore failure on unload)
            let unloadProc = Process()
            unloadProc.executableURL = URL(fileURLWithPath: "/bin/launchctl")
            unloadProc.arguments = ["unload", url.path]
            try? unloadProc.run()
            unloadProc.waitUntilExit()

            // Load and verify
            let loadProc = Process()
            let errPipe = Pipe()
            loadProc.standardError = errPipe
            loadProc.executableURL = URL(fileURLWithPath: "/bin/launchctl")
            loadProc.arguments = ["load", "-w", url.path]
            do {
                try loadProc.run()
                let errData = errPipe.fileHandleForReading.readDataToEndOfFile()
                loadProc.waitUntilExit()
                if loadProc.terminationStatus != 0 {
                    let errMsg = String(data: errData, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                    return .failure(.launchctlFailed(action: "load", status: loadProc.terminationStatus, message: errMsg))
                }
            } catch {
                return .failure(.launchctlFailed(action: "load", status: -1, message: error.localizedDescription))
            }

            guard FileManager.default.fileExists(atPath: url.path) else {
                return .failure(.fileWriteFailed("Plist file not found after creation."))
            }
            return .success(())
        } else {
            let process = Process()
            let errPipe = Pipe()
            process.standardError = errPipe
            process.executableURL = URL(fileURLWithPath: "/bin/launchctl")
            process.arguments = ["unload", "-w", url.path]
            try? process.run()
            process.waitUntilExit()

            if FileManager.default.fileExists(atPath: url.path) {
                do {
                    try FileManager.default.removeItem(at: url)
                } catch {
                    return .failure(.fileRemoveFailed(error.localizedDescription))
                }
            }
            return .success(())
        }
    }
}

// MARK: - Settings State Model
final class AwakeSettingsModel: ObservableObject {
    enum SettingsTab: String, CaseIterable, Identifiable {
        case general = "General"
        case automations = "Automations"
        case diagnostics = "System Test"
        case about = "About"

        var id: String { rawValue }
        var icon: String {
            switch self {
            case .general: return "gearshape"
            case .automations: return "sparkles"
            case .diagnostics: return "checkmark.shield"
            case .about: return "info.circle"
            }
        }
    }

    @Published var selectedTab: SettingsTab = .general
    @Published var startAtLogin: Bool = LoginItemManager.isEnabled
    @Published var isLaunchAgentLoaded: Bool = false
    @Published var loginItemError: String? = nil

    func checkLaunchAgentStatus() {
        let isFile = LoginItemManager.isEnabled
        let isLoaded = LoginItemManager.isLoadedInLaunchctl()
        DispatchQueue.main.async {
            self.startAtLogin = isFile
            self.isLaunchAgentLoaded = isFile && isLoaded
        }
    }

    func checkSystemStatus() {
        checkSudoersStatus()
        checkLaunchAgentStatus()
    }

    func toggleStartAtLogin(_ enabled: Bool) {
        let result = LoginItemManager.setEnabled(enabled)
        switch result {
        case .success:
            self.startAtLogin = enabled
            self.isLaunchAgentLoaded = enabled
            UserDefaults.standard.set(enabled, forKey: "startAtLogin")
            self.loginItemError = nil
        case .failure(let error):
            self.startAtLogin = LoginItemManager.isEnabled
            self.isLaunchAgentLoaded = LoginItemManager.isEnabled && LoginItemManager.isLoadedInLaunchctl()
            self.loginItemError = error.localizedDescription
        }
    }

    @Published var sudoersConfigured: Bool = false
    @Published var isCheckingSudoers: Bool = false
    @Published var pmsetOutput: String = ""
    @Published var sleepBlockers: [SleepBlocker] = []
    @Published var historyEvents: [HistoryEntry] = []
    @Published var isTestingAssertion: Bool = false
    @Published var testResultSummary: String? = nil

    struct SleepBlocker: Identifiable, Hashable {
        let id: String
        let pid: String
        let processName: String
        let assertionType: String
        let reason: String
        let isAwake: Bool
    }

    struct HistoryEntry: Decodable, Identifiable, Hashable {
        let timestamp: Date
        let event: String
        let reason: String?

        var id: String { "\(timestamp.timeIntervalSince1970)-\(event)-\(reason ?? "")" }
    }

    // Add Rule Sheet State
    @Published var showingAddRuleSheet: Bool = false
    @Published var addRuleTab: Int = 0
    @Published var newRuleSmartActive: Bool = true
    @Published var customProcessName: String = ""
    @Published var customProcessDisplayName: String = ""

    // Installed Applications Scanner for Add Rule
    struct InstalledAppItem: Identifiable, Hashable {
        let id: String
        let name: String
        let bundleID: String
        let path: String
    }

    @Published var installedApps: [InstalledAppItem] = []
    @Published var appSearchText: String = ""

    var filteredInstalledApps: [InstalledAppItem] {
        let query = appSearchText.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if query.isEmpty {
            return installedApps
        }
        return installedApps.filter { $0.name.lowercased().contains(query) || $0.bundleID.lowercased().contains(query) }
    }

    func scanInstalledApps() {
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let fm = FileManager.default
            let dirs = ["/Applications", "/System/Applications", "\(NSHomeDirectory())/Applications"]
            var items: [InstalledAppItem] = []
            var seenIDs = Set<String>()

            for dir in dirs {
                guard let contents = try? fm.contentsOfDirectory(atPath: dir) else { continue }
                for item in contents where item.hasSuffix(".app") {
                    let fullPath = (dir as NSString).appendingPathComponent(item)
                    guard let bundle = Bundle(path: fullPath),
                          let bundleID = bundle.bundleIdentifier,
                          !seenIDs.contains(bundleID) else { continue }
                    seenIDs.insert(bundleID)
                    let displayName = fm.displayName(atPath: fullPath).replacingOccurrences(of: ".app", with: "")
                    items.append(InstalledAppItem(id: bundleID, name: displayName, bundleID: bundleID, path: fullPath))
                }
            }
            let sorted = items.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
            DispatchQueue.main.async {
                self?.installedApps = sorted
            }
        }
    }

    init() {
        let isConfigured = LoginItemManager.isEnabled
        self.startAtLogin = isConfigured || (UserDefaults.standard.object(forKey: "startAtLogin") as? Bool ?? false)
    }

    func checkSudoersStatus() {
        guard !isCheckingSudoers else { return }
        isCheckingSudoers = true

        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let configured = SystemMonitor.checkSudoersConfigured()
            DispatchQueue.main.async {
                self?.isCheckingSudoers = false
                self?.sudoersConfigured = configured
            }
        }
    }

    func inspectAssertions() {
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let process = Process()
            let pipe = Pipe()
            process.executableURL = URL(fileURLWithPath: "/usr/bin/pmset")
            process.arguments = ["-g", "assertions"]
            process.standardOutput = pipe
            process.standardError = pipe
            try? process.run()
            let data = pipe.fileHandleForReading.readDataToEndOfFile()
            process.waitUntilExit()
            let text = String(data: data, encoding: .utf8) ?? "Unable to read pmset assertions."

            DispatchQueue.main.async {
                self?.pmsetOutput = text
                self?.sleepBlockers = Self.parseSleepBlockers(from: text)
            }
        }
    }

    static func parseSleepBlockers(from pmsetOutput: String) -> [SleepBlocker] {
        // Matches lines like: pid 412(caffeinate): [0x0000...] 00:01:23 PreventUserIdleSystemSleep named: "..."
        let pattern = #"pid\s+(\d+)\(([^)]+)\):.*?\b(PreventUserIdleSystemSleep|PreventSystemSleep|PreventUserIdleDisplaySleep|NoIdleSleepAssertion|NoDisplaySleepAssertion)\b(?:\s+named:\s+"([^"]*)")?"#
        guard let regex = try? NSRegularExpression(pattern: pattern) else { return [] }
        var results: [SleepBlocker] = []
        var seen = Set<String>()
        for line in pmsetOutput.components(separatedBy: .newlines) {
            let range = NSRange(line.startIndex..., in: line)
            guard let match = regex.firstMatch(in: line, range: range),
                  let pidRange = Range(match.range(at: 1), in: line),
                  let procRange = Range(match.range(at: 2), in: line),
                  let typeRange = Range(match.range(at: 3), in: line) else { continue }
            let pid = String(line[pidRange])
            let proc = String(line[procRange])
            let assertionType = String(line[typeRange])
            let reason: String
            if match.range(at: 4).location != NSNotFound, let rRange = Range(match.range(at: 4), in: line) {
                reason = String(line[rRange])
            } else {
                reason = ""
            }
            let key = "\(pid)-\(proc)-\(assertionType)-\(reason)"
            if seen.insert(key).inserted {
                results.append(SleepBlocker(
                    id: key,
                    pid: pid,
                    processName: proc,
                    assertionType: assertionType,
                    reason: reason,
                    isAwake: proc == "caffeinate" || reason.localizedCaseInsensitiveContains("awake")
                ))
            }
        }
        return results
    }

    func loadRecentHistory(model: AwakePopoverModel) {
        model.fetchHistoryJSON(limit: 15) { [weak self] data in
            guard let data else { return }
            let decoder = JSONDecoder()
            decoder.dateDecodingStrategy = .custom { decoder in
                let container = try decoder.singleValueContainer()
                let value = try container.decode(String.self)
                let fractional = ISO8601DateFormatter()
                fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
                if let date = fractional.date(from: value) { return date }
                let standard = ISO8601DateFormatter()
                standard.formatOptions = [.withInternetDateTime]
                if let date = standard.date(from: value) { return date }
                throw DecodingError.dataCorruptedError(in: container, debugDescription: "Invalid date: \(value)")
            }
            if let entries = try? decoder.decode([HistoryEntry].self, from: data) {
                self?.historyEvents = entries.reversed()
            }
        }
    }

    func runSelfTest(model: AwakePopoverModel) {
        isTestingAssertion = true
        testResultSummary = "Testing sleep lock with macOS…"

        let wasActive = model.status?.active == true

        let inspectAssertions: () -> Void = { [weak self] in
            DispatchQueue.global(qos: .userInitiated).async {
                let process = Process()
                let pipe = Pipe()
                process.executableURL = URL(fileURLWithPath: "/usr/bin/pmset")
                process.arguments = ["-g", "assertions"]
                process.standardOutput = pipe
                process.standardError = pipe
                try? process.run()
                let data = pipe.fileHandleForReading.readDataToEndOfFile()
                process.waitUntilExit()
                let output = String(data: data, encoding: .utf8) ?? ""

                DispatchQueue.main.async {
                    guard let self = self else { return }
                    self.pmsetOutput = output
                    self.sleepBlockers = Self.parseSleepBlockers(from: output)
                    let hasCaffeinate = output.contains("caffeinate")
                    let hasIdleSleep = output.contains("PreventUserIdleSystemSleep")

                    if hasCaffeinate || hasIdleSleep {
                        self.testResultSummary = "✅ All systems normal. Your Mac won't sleep while Awake is active."
                    } else {
                        self.testResultSummary = "Sleep lock check completed. View details below."
                    }

                    if !wasActive {
                        model.performAction(["off"]) {
                            self.isTestingAssertion = false
                        }
                    } else {
                        self.isTestingAssertion = false
                    }
                }
            }
        }

        if !wasActive {
            model.performAction(["on", "3600s"]) {
                inspectAssertions()
            }
        } else {
            inspectAssertions()
        }
    }

    func configureSudoersOnce() {
        PermissionManager.configureSudoers { [weak self] result in
            switch result {
            case .success:
                self?.checkSudoersStatus()
                self?.testResultSummary = "✅ Sudoers configured successfully."
            case .failure(let error):
                self?.testResultSummary = "⚠️ \(error.localizedDescription)"
            }
        }
    }
}

// MARK: - Utilities
struct AppKitUtils {
    static func appIcon() -> NSImage {
        if let icon = NSImage(named: NSImage.applicationIconName) {
            return icon
        }
        let fallback = Bundle.main.url(forResource: "AppIcon", withExtension: "icns").flatMap { NSImage(contentsOf: $0) }
        return fallback ?? NSImage(systemSymbolName: "bolt.fill", accessibilityDescription: "Awake")!
    }
}
