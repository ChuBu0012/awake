import AppKit
import Combine
import Foundation

// MARK: - Hardened Permission Manager for Sudoers Setup
enum PermissionError: LocalizedError {
    case scriptNotFound
    case failed(String)
    case cancelled

    var errorDescription: String? {
        switch self {
        case .scriptNotFound: return "setup-sudoers.sh not found. Run 'make setup' in Terminal."
        case .failed(let msg): return msg
        case .cancelled: return "User cancelled authorization."
        }
    }
}

enum PermissionManager {
    static func escapeAppleScriptString(_ str: String) -> String {
        return str
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "\"", with: "\\\"")
    }

    static func escapeShellArg(_ str: String) -> String {
        return "'" + str.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    static func findSetupScript() -> String? {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let candidates = [
            Bundle.main.url(forResource: "setup-sudoers", withExtension: "sh")?.path,
            Bundle.main.resourcePath.map { "\($0)/setup-sudoers.sh" },
            Bundle.main.bundleURL.appendingPathComponent("Contents/Resources/setup-sudoers.sh").path,
            "\(home)/.local/lib/awake/setup-sudoers.sh",
            FileManager.default.currentDirectoryPath + "/scripts/setup-sudoers.sh"
        ].compactMap { $0 }.filter { FileManager.default.isExecutableFile(atPath: $0) || FileManager.default.fileExists(atPath: $0) }
        return candidates.first
    }

    static func configureSudoers(completion: @escaping (Result<Void, PermissionError>) -> Void) {
        guard let scriptPath = findSetupScript() else {
            completion(.failure(.scriptNotFound))
            return
        }

        let currentUser = NSUserName()
        let escapedScriptPath = escapeShellArg(scriptPath)
        let escapedUser = escapeShellArg(currentUser)
        let shellCmd = "/bin/bash \(escapedScriptPath) \(escapedUser)"
        let appleScriptCmd = "do shell script \"\(escapeAppleScriptString(shellCmd))\" with administrator privileges"

        DispatchQueue.global(qos: .userInitiated).async {
            var error: NSDictionary?
            if let scriptObject = NSAppleScript(source: appleScriptCmd) {
                scriptObject.executeAndReturnError(&error)
            } else {
                error = [NSAppleScript.errorMessage: "Failed to initialize AppleScript engine."]
            }

            DispatchQueue.main.async {
                if let error = error {
                    let errStr = error[NSAppleScript.errorMessage] as? String ?? "Authorization failed"
                    if errStr.contains("User canceled") || errStr.contains("canceled") {
                        completion(.failure(.cancelled))
                    } else {
                        completion(.failure(.failed(errStr)))
                    }
                } else {
                    completion(.success(()))
                }
            }
        }
    }
}

final class AwakePopoverModel: ObservableObject {
    @Published private(set) var status: AwakeStatus?
    @Published private(set) var currentDuration = 3_600
    @Published private(set) var isBusy = false
    @Published private(set) var sudoersConfigured = false
    @Published private(set) var remainingSeconds = 0
    @Published private(set) var timeRemainingFormatted: String?
    @Published private(set) var isThermalThrottled = false
    @Published var showingLidPrompt = false
    @Published var lidPromptDontAskAgain = false
    @Published var skipLidPromptOnTurnOn: Bool = UserDefaults.standard.bool(forKey: "awake.skipLidPromptOnTurnOn") {
        didSet {
            UserDefaults.standard.set(skipLidPromptOnTurnOn, forKey: "awake.skipLidPromptOnTurnOn")
        }
    }
    @Published var globalHotKeyEnabled: Bool = (UserDefaults.standard.object(forKey: "awake.globalHotKeyEnabled") as? Bool ?? true) {
        didSet {
            UserDefaults.standard.set(globalHotKeyEnabled, forKey: "awake.globalHotKeyEnabled")
        }
    }
    @Published var errorMessage: String?

    private let workQueue = DispatchQueue(label: "app.awake.cli", qos: .userInitiated)
    private let cliPath: String
    private var refreshInFlight = false
    private var needsRefreshAgain = false
    private var countdownTimer: Timer?
    private var lastSelfCLICompletionTime: TimeInterval = 0

    var isRecentSelfCLIActivity: Bool {
        refreshInFlight || isBusy || (ProcessInfo.processInfo.systemUptime - lastSelfCLICompletionTime) < 0.6
    }

    init(bundleURL: URL = Bundle.main.bundleURL) {
        self.cliPath = Self.resolveCLIPath(bundleURL: bundleURL)
        checkSudoersStatus()
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleThermalNotification),
            name: ProcessInfo.thermalStateDidChangeNotification,
            object: nil
        )
        evaluateThermalState(triggerRefresh: false)
    }

    deinit {
        stopCountdownTimer()
        NotificationCenter.default.removeObserver(self)
    }

    @objc private func handleThermalNotification() {
        DispatchQueue.main.async { [weak self] in
            self?.evaluateThermalState(triggerRefresh: true)
        }
    }

    private func evaluateThermalState(triggerRefresh: Bool) {
        let state = ProcessInfo.processInfo.thermalState
        let throttled = (state == .serious || state == .critical)
        let changed = (throttled != self.isThermalThrottled)
        self.isThermalThrottled = throttled

        if triggerRefresh && changed {
            refresh()
        }
    }

    func clearError() {
        errorMessage = nil
    }

    func refresh() {
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            if self.refreshInFlight {
                self.needsRefreshAgain = true
                return
            }
            self.refreshInFlight = true
            self.executeRefresh()
        }
    }

    private func executeRefresh() {
        let bundleIDs = Set(NSWorkspace.shared.runningApplications.compactMap(\.bundleIdentifier).filter { !$0.isEmpty })
        let thermalThrottled = self.isThermalThrottled
        let ownerPID = ProcessInfo.processInfo.processIdentifier

        workQueue.async { [weak self] in
            guard let self else { return }
            var tickArguments = [
                "tick",
                "--automation-owner-pid", "\(ownerPID)",
                "--thermal-throttled", thermalThrottled ? "true" : "false",
                "--json"
            ]
            if let snapshot = SystemMonitor.readPowerAndLid() {
                tickArguments += ["--on-ac", snapshot.onAC ? "true" : "false"]
                if let batteryPercent = snapshot.batteryPercent {
                    tickArguments += ["--battery-percent", "\(batteryPercent)"]
                }
                if let lidClosed = snapshot.lidClosed {
                    tickArguments += ["--lid-closed", lidClosed ? "true" : "false"]
                }
            }
            for bundleID in bundleIDs {
                tickArguments += ["--bundle-id", bundleID]
            }

            let result = self.runCLI(tickArguments)
            let decoded = result.succeeded ? Self.decodeStatus(result.stdout) : nil
            let completedAt = ProcessInfo.processInfo.systemUptime

            DispatchQueue.main.async {
                self.lastSelfCLICompletionTime = completedAt
                self.refreshInFlight = false
                let shouldRerun = self.needsRefreshAgain
                self.needsRefreshAgain = false

                if let decoded {
                    if StatusUpdatePolicy.shouldPublish(previous: self.status, next: decoded) {
                        self.status = decoded
                    }
                    self.updateRemainingDuration(from: decoded)
                }

                if shouldRerun {
                    self.refresh()
                }
            }
        }
    }

    var shouldPromptForLidOnTurnOn: Bool {
        status?.isManualActive != true && status?.lidSupportEnabled != true && !skipLidPromptOnTurnOn
    }

    func toggleAwake(ownerPID: Int32 = ProcessInfo.processInfo.processIdentifier) {
        guard !isBusy else { return }

        if status?.isManualActive == true {
            performAction(["off"])
            return
        }

        if shouldPromptForLidOnTurnOn {
            lidPromptDontAskAgain = false
            showingLidPrompt = true
            return
        }

        turnOnAwake(withLidSupport: false, ownerPID: ownerPID)
    }

    func cancelLidPrompt() {
        showingLidPrompt = false
        lidPromptDontAskAgain = false
    }

    func confirmTurnOn(withLidSupport: Bool, dontAskAgain: Bool, ownerPID: Int32 = ProcessInfo.processInfo.processIdentifier) {
        showingLidPrompt = false
        lidPromptDontAskAgain = false
        if dontAskAgain {
            skipLidPromptOnTurnOn = true
        }

        guard withLidSupport else {
            turnOnAwake(withLidSupport: false, ownerPID: ownerPID)
            return
        }

        if sudoersConfigured {
            turnOnAwake(withLidSupport: true, ownerPID: ownerPID)
            return
        }

        isBusy = true
        errorMessage = nil
        PermissionManager.configureSudoers { [weak self] result in
            guard let self else { return }
            self.isBusy = false
            switch result {
            case .success:
                self.checkSudoersStatus()
                self.turnOnAwake(withLidSupport: true, ownerPID: ownerPID)
            case .failure(let error):
                let warning: String
                if case .cancelled = error {
                    warning = "Awake is on, but closed-lid mode was not enabled because authorization was cancelled."
                } else {
                    warning = "Awake is on, but closed-lid mode could not be enabled: \(error.localizedDescription)"
                }
                self.turnOnAwake(withLidSupport: false, ownerPID: ownerPID, warningBanner: warning)
            }
        }
    }

    func turnOnAwake(withLidSupport: Bool, ownerPID: Int32 = ProcessInfo.processInfo.processIdentifier, warningBanner: String? = nil) {
        var arguments = ["on", currentDuration > 0 ? "\(currentDuration)s" : "indefinite"]
        arguments += ["--owner-pid", "\(ownerPID)"]
        if withLidSupport {
            arguments.append("--lid-session")
        }
        performAction(arguments) { [weak self] in
            if let warningBanner, self?.errorMessage == nil {
                self?.errorMessage = warningBanner
            }
        }
    }

    func selectDuration(_ seconds: Int, ownerPID: Int32 = ProcessInfo.processInfo.processIdentifier) {
        currentDuration = seconds
        guard status?.requests.contains(where: { $0.source == "manual" }) == true else { return }
        guard !isBusy else { return }
        let duration = seconds > 0 ? "\(seconds)s" : "indefinite"
        var arguments = ["on", duration, "--owner-pid", "\(ownerPID)"]
        if status?.isLidSessionActive == true {
            arguments.append("--lid-session")
        }
        performAction(arguments)
    }

    func toggleBatteryGuard() {
        guard !isBusy else { return }
        let enabled = status?.batteryGuardEnabled != true
        performAction(["set", "battery-guard", enabled ? "on" : "off"])
    }

    func setBatteryGuardThreshold(_ percent: Int) {
        guard !isBusy else { return }
        performAction(["set", "battery-threshold", "\(percent)"])
    }

    func setClamshellTimeoutMinutes(_ minutes: Int) {
        guard !isBusy else { return }
        let value = minutes <= 0 ? "off" : "\(minutes)m"
        performAction(["set", "clamshell-timeout", value])
    }

    func setDisplayAwake(_ enabled: Bool) {
        guard !isBusy else { return }
        performAction(["set", "display-awake", enabled ? "on" : "off"])
    }

    func setAutomationsACOnly(_ enabled: Bool) {
        guard !isBusy else { return }
        performAction(["set", "automations-ac-only", enabled ? "on" : "off"])
    }

    func toggleSnooze() {
        guard !isBusy else { return }
        let arg = (status?.isSnoozed == true) ? "off" : "30m"
        performAction(["snooze", arg])
    }

    func toggleLidSupport() {
        let currentlyOn = (status?.lidSupportEnabled == true || status?.isLidSessionActive == true)
        setLidSupport(!currentlyOn)
    }

    func setLidSupport(_ enabled: Bool) {
        guard !isBusy else { return }
        performAction(["set", "lid-support", enabled ? "on" : "off"])
    }

    func checkSudoersStatus() {
        workQueue.async { [weak self] in
            let configured = SystemMonitor.checkSudoersConfigured()
            DispatchQueue.main.async {
                self?.sudoersConfigured = configured
            }
        }
    }

    func recover() {
        guard !isBusy else { return }
        performAction(["recover"])
    }

    func fetchHistoryJSON(limit: Int = 15, completion: @escaping (Data?) -> Void) {
        workQueue.async { [weak self] in
            guard let self else { return }
            let result = self.runCLI(["history", "--limit", "\(limit)", "--json"])
            let data = result.succeeded ? result.stdout.data(using: .utf8) : nil
            DispatchQueue.main.async {
                completion(data)
            }
        }
    }

    func requestSudoersPermission(completion: ((Bool) -> Void)? = nil) {
        PermissionManager.configureSudoers { [weak self] result in
            switch result {
            case .success:
                self?.checkSudoersStatus()
                self?.performAction(["set", "lid-support", "on"])
                completion?(true)
            case .failure(let error):
                if case .cancelled = error {
                    // User explicitly cancelled authorization prompt
                } else {
                    self?.errorMessage = error.localizedDescription
                }
                completion?(false)
            }
        }
    }

    func addAppRule(name: String, bundleID: String, appPath: String? = nil, smartActive: Bool = false) {
        guard !isBusy else { return }
        let ruleID = "app-\(UUID().uuidString.lowercased())"
        var args = ["rule", "app", ruleID, name, bundleID]
        if let appPath, !appPath.isEmpty {
            args.append(appPath)
            if smartActive {
                args.append("--smart")
            }
        }
        performAction(args)
    }

    func setRuleMode(ruleID: String, kind: String, appPath: String? = nil) {
        guard !isBusy else { return }
        var args = ["rule", "mode", ruleID, kind]
        if let appPath, !appPath.isEmpty {
            args += ["--app-path", appPath]
        }
        performAction(args)
    }

    func addProcessRule(name: String, processName: String? = nil, bundleID: String? = nil) {
        guard !isBusy else { return }
        var proc = (processName ?? name).trimmingCharacters(in: .whitespacesAndNewlines)
        if proc.contains("/") {
            proc = URL(fileURLWithPath: proc).lastPathComponent
        }
        guard !proc.isEmpty else { return }
        let displayName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let ruleName = displayName.isEmpty ? proc : displayName
        let ruleID = "process-\(UUID().uuidString.lowercased())"
        var args = ["rule", "process", ruleID, ruleName, proc]
        if let bID = bundleID, !bID.isEmpty {
            args.append(bID)
        }
        performAction(args)
    }

    func performRuleAction(_ action: String, ruleID: String) {
        guard !isBusy else { return }
        performAction(["rule", action, ruleID])
    }

    func releaseLease(_ leaseID: String) {
        guard !isBusy else { return }
        performAction(["release", leaseID])
    }

    func endSession() {
        stopCountdownTimer()
        _ = runCLI(["session-end"])
    }

    func performAction(_ arguments: [String], completion: (() -> Void)? = nil) {
        isBusy = true
        errorMessage = nil
        var actionArgs = arguments
        if !actionArgs.contains("--json"), let cmd = actionArgs.first,
           ["on", "start", "off", "stop", "set", "rule", "recover", "tick", "status", "release", "snooze"].contains(cmd) {
            actionArgs.append("--json")
        }

        workQueue.async { [weak self] in
            guard let self else { return }
            let result = self.runCLI(actionArgs)
            let rawError = result.stderr.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? result.stdout : result.stderr
            let detail = Self.stripANSI(rawError).trimmingCharacters(in: .whitespacesAndNewlines)

            var decoded = result.succeeded ? Self.decodeStatus(result.stdout) : nil
            if decoded == nil {
                let statusResult = self.runCLI(["status", "--json"])
                if statusResult.succeeded {
                    decoded = Self.decodeStatus(statusResult.stdout)
                }
            }
            let completedAt = ProcessInfo.processInfo.systemUptime

            DispatchQueue.main.async {
                self.lastSelfCLICompletionTime = completedAt
                self.isBusy = false
                if !result.succeeded {
                    self.errorMessage = detail.isEmpty ? "Action could not be completed. Check CLI and system permissions." : detail
                }
                if let decoded {
                    self.status = decoded
                    self.updateRemainingDuration(from: decoded)
                }
                completion?()
            }
        }
    }

    private func runCLI(_ arguments: [String]) -> CLIResult {
        executeCLI(arguments)
    }

    private func executeCLI(_ arguments: [String], timeoutSeconds: Double = 6.0) -> CLIResult {
        guard FileManager.default.isExecutableFile(atPath: cliPath) else {
            return CLIResult(stdout: "", stderr: "Awake CLI executable not found at: \(cliPath)", succeeded: false)
        }

        let process = Process()
        let stdoutPipe = Pipe()
        let stderrPipe = Pipe()
        process.executableURL = URL(fileURLWithPath: cliPath)
        process.arguments = arguments
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe

        let stdoutHandle = stdoutPipe.fileHandleForReading
        let stderrHandle = stderrPipe.fileHandleForReading
        var stdoutData = Data()
        var stderrData = Data()
        let dataLock = NSLock()
        let semaphore = DispatchSemaphore(value: 0)

        stdoutHandle.readabilityHandler = { handle in
            let chunk = handle.availableData
            if !chunk.isEmpty {
                dataLock.lock()
                stdoutData.append(chunk)
                dataLock.unlock()
            }
        }
        stderrHandle.readabilityHandler = { handle in
            let chunk = handle.availableData
            if !chunk.isEmpty {
                dataLock.lock()
                stderrData.append(chunk)
                dataLock.unlock()
            }
        }
        process.terminationHandler = { _ in
            semaphore.signal()
        }

        do {
            try process.run()
        } catch {
            stdoutHandle.readabilityHandler = nil
            stderrHandle.readabilityHandler = nil
            try? stdoutHandle.close()
            try? stderrHandle.close()
            return CLIResult(stdout: "", stderr: error.localizedDescription, succeeded: false)
        }

        let waitResult = semaphore.wait(timeout: .now() + timeoutSeconds)
        if waitResult == .timedOut {
            process.terminate()
            if semaphore.wait(timeout: .now() + 0.5) == .timedOut {
                kill(process.processIdentifier, SIGKILL)
                _ = semaphore.wait(timeout: .now() + 0.5)
            }
        }

        stdoutHandle.readabilityHandler = nil
        stderrHandle.readabilityHandler = nil
        let remainingStdout = stdoutHandle.readDataToEndOfFile()
        let remainingStderr = stderrHandle.readDataToEndOfFile()
        try? stdoutHandle.close()
        try? stderrHandle.close()

        dataLock.lock()
        stdoutData.append(remainingStdout)
        stderrData.append(remainingStderr)
        let finalStdout = stdoutData
        let finalStderr = stderrData
        dataLock.unlock()

        let outText = String(data: finalStdout, encoding: .utf8) ?? ""
        let errText = String(data: finalStderr, encoding: .utf8) ?? ""
        let succeeded = (waitResult != .timedOut && process.terminationStatus == 0)
        return CLIResult(stdout: outText, stderr: errText, succeeded: succeeded)
    }

    private func updateRemainingDuration(from status: AwakeStatus) {
        if let lease = status.requests.first(where: { $0.source == "manual" }), let expires = lease.expiresAt {
            let remaining = max(0, Int(expires.timeIntervalSinceNow))
            self.remainingSeconds = remaining
            self.currentDuration = StatusUpdatePolicy.durationSelection(forRemainingSeconds: remaining)
            self.timeRemainingFormatted = Self.formatSeconds(remaining)
            self.startCountdownTimerIfNeeded()
        } else if status.requests.contains(where: { $0.source == "manual" }) {
            self.remainingSeconds = 0
            self.currentDuration = 0
            self.timeRemainingFormatted = "Until stopped"
            self.stopCountdownTimer()
        } else {
            self.remainingSeconds = 0
            self.timeRemainingFormatted = nil
            self.stopCountdownTimer()
        }
    }

    private func startCountdownTimerIfNeeded() {
        guard countdownTimer == nil else { return }
        let timer = Timer(timeInterval: 1.0, repeats: true) { [weak self] _ in
            guard let self else { return }
            if self.remainingSeconds > 0 {
                self.remainingSeconds -= 1
                self.timeRemainingFormatted = Self.formatSeconds(self.remainingSeconds)
                if self.remainingSeconds == 0 {
                    self.refresh()
                }
            }
        }
        RunLoop.main.add(timer, forMode: .common)
        countdownTimer = timer
    }

    private func stopCountdownTimer() {
        countdownTimer?.invalidate()
        countdownTimer = nil
    }

    private static func formatSeconds(_ seconds: Int) -> String {
        if seconds >= 3600 {
            let hours = seconds / 3600
            let mins = (seconds % 3600) / 60
            return "\(hours)h \(mins)m"
        } else if seconds >= 60 {
            let mins = seconds / 60
            let secs = seconds % 60
            return "\(mins)m \(secs)s"
        } else if seconds > 0 {
            return "\(seconds)s"
        } else {
            return "Expired"
        }
    }

    private static func resolveCLIPath(bundleURL: URL) -> String {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let bundledResource = Bundle.main.url(forResource: "awake", withExtension: nil)?.path
        let resourceFolder = Bundle.main.resourcePath.map { "\($0)/awake" }
        let bundledCLI = bundleURL.appendingPathComponent("Contents/Resources/awake", isDirectory: false).path
        let execDir = Bundle.main.executableURL?.deletingLastPathComponent().appendingPathComponent("awake").path
        let cwdBuild = FileManager.default.currentDirectoryPath + "/build/awake"

        let candidates = [
            bundledResource,
            resourceFolder,
            bundledCLI,
            execDir,
            "\(home)/.local/bin/awake",
            "/opt/homebrew/bin/awake",
            "/usr/local/bin/awake",
            cwdBuild
        ].compactMap { $0 }

        return candidates.first(where: { FileManager.default.isExecutableFile(atPath: $0) }) ?? "/usr/bin/false"
    }

    private static func decodeStatus(_ output: String) -> AwakeStatus? {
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
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Invalid RFC3339 date: \(value)")
        }
        return output.data(using: .utf8).flatMap { try? decoder.decode(AwakeStatus.self, from: $0) }
    }

    private static func stripANSI(_ output: String) -> String {
        output.replacingOccurrences(of: "\u{001B}\\[[0-9;]*m", with: "", options: .regularExpression)
    }
}

private struct CLIResult {
    let stdout: String
    let stderr: String
    let succeeded: Bool
}
