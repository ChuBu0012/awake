import AppKit
import Foundation
import IOKit
import IOKit.ps

struct SystemPowerSnapshot {
    let onAC: Bool
    let batteryPercent: Int?
    let lidClosed: Bool?
}

enum SystemMonitor {
    /// Reads power source (AC/battery) and clamshell lid state natively via IOKit without spawning subprocesses.
    static func readPowerAndLid() -> SystemPowerSnapshot? {
        guard let info = IOPSCopyPowerSourcesInfo()?.takeRetainedValue() else {
            return nil
        }

        let sourceType = IOPSGetProvidingPowerSourceType(info)?.takeRetainedValue() as? String
        var onAC = (sourceType == nil || sourceType == kIOPSACPowerValue)
        var batteryPercent: Int?

        if let sources = IOPSCopyPowerSourcesList(info)?.takeRetainedValue() as? [CFTypeRef] {
            for source in sources {
                guard let desc = IOPSGetPowerSourceDescription(info, source)?.takeUnretainedValue() as? [String: Any] else {
                    continue
                }
                if let type = desc[kIOPSTypeKey] as? String, type != kIOPSInternalBatteryType {
                    continue
                }
                if let state = desc[kIOPSPowerSourceStateKey] as? String {
                    onAC = (state == kIOPSACPowerValue)
                }
                if let current = desc[kIOPSCurrentCapacityKey] as? Int,
                   let maxCapacity = desc[kIOPSMaxCapacityKey] as? Int,
                   maxCapacity > 0 {
                    let pct = Int((Double(current) / Double(maxCapacity) * 100.0).rounded())
                    batteryPercent = min(100, max(0, pct))
                }
                break
            }
        }

        return SystemPowerSnapshot(
            onAC: onAC,
            batteryPercent: batteryPercent,
            lidClosed: readLidClosed()
        )
    }

    /// Reads AppleClamshellState directly from IOPMrootDomain.
    static func readLidClosed() -> Bool? {
        let mainPort: mach_port_t = 0 // kIOMainPortDefault (macOS 12+)
        let service = IOServiceGetMatchingService(mainPort, IOServiceMatching("IOPMrootDomain"))
        guard service != IO_OBJECT_NULL else {
            return nil
        }
        defer { IOObjectRelease(service) }
        guard let prop = IORegistryEntryCreateCFProperty(service, "AppleClamshellState" as CFString, kCFAllocatorDefault, 0)?.takeRetainedValue() else {
            return nil
        }
        return prop as? Bool
    }

    /// Checks whether passwordless sudo for `pmset -a disablesleep` is configured
    /// without mutating the current SleepDisabled value.
    static func checkSudoersConfigured() -> Bool {
        let readProc = Process()
        let pipe = Pipe()
        readProc.executableURL = URL(fileURLWithPath: "/usr/bin/pmset")
        readProc.arguments = ["-g"]
        readProc.standardOutput = pipe
        readProc.standardError = pipe
        do {
            try readProc.run()
        } catch {
            return false
        }
        let outputData = pipe.fileHandleForReading.readDataToEndOfFile()
        readProc.waitUntilExit()

        let output = String(data: outputData, encoding: .utf8) ?? ""
        var baseline = "0"
        for line in output.components(separatedBy: .newlines) {
            let parts = line.split(whereSeparator: \.isWhitespace)
            if parts.count >= 2 && parts[0] == "SleepDisabled" {
                let value = String(parts[1])
                if value == "0" || value == "1" {
                    baseline = value
                }
                break
            }
        }

        let sudoProc = Process()
        let nullOut = Pipe()
        sudoProc.executableURL = URL(fileURLWithPath: "/usr/bin/sudo")
        sudoProc.arguments = ["-n", "/usr/bin/pmset", "-a", "disablesleep", baseline]
        sudoProc.standardOutput = nullOut
        sudoProc.standardError = nullOut
        do {
            try sudoProc.run()
        } catch {
            return false
        }
        sudoProc.waitUntilExit()
        return sudoProc.terminationStatus == 0
    }

    /// Resolves the same private state directory as Go's `store.DefaultDirectory`.
    static func stateDirectoryPath() -> String {
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let base: String
        if let xdg = ProcessInfo.processInfo.environment["XDG_CONFIG_HOME"], xdg.hasPrefix("/") {
            base = xdg
        } else {
            base = (home as NSString).appendingPathComponent(".config")
        }
        return (base as NSString).appendingPathComponent("awake")
    }

    /// Shared check for whether a rule's associated application is currently running.
    static func isAppOpen(for rule: AwakeStatus.Rule) -> Bool {
        if rule.appOpen == true { return true }
        let running = NSWorkspace.shared.runningApplications
        if let bundleID = rule.bundleID, running.contains(where: { $0.bundleIdentifier == bundleID }) {
            return true
        }
        let lower = rule.name.lowercased()
        for (keyword, bundleIDs) in knownAppBundleHints where lower.contains(keyword) {
            if running.contains(where: { app in
                guard let id = app.bundleIdentifier else { return false }
                return bundleIDs.contains(id)
            }) {
                return true
            }
        }
        return false
    }

    private static let knownAppBundleHints: [(String, Set<String>)] = [
        ("visual studio code", ["com.microsoft.VSCode", "com.microsoft.VSCodeInsiders"]),
        ("code", ["com.microsoft.VSCode", "com.microsoft.VSCodeInsiders"]),
        ("cursor", ["com.todesktop.230313mzl4w4u92", "com.cursor.Cursor"]),
        ("claude", ["com.anthropic.claude-desktop"]),
        ("chatgpt", ["com.openai.chat"]),
        ("antigravity", ["com.google.antigravity"]),
        ("xcode", ["com.apple.dt.Xcode"]),
        ("iterm", ["com.googlecode.iterm2"]),
        ("terminal", ["com.apple.Terminal"]),
        ("ghostty", ["com.mitchellh.ghostty"]),
        ("warp", ["dev.warp.Warp-Stable"]),
        ("docker", ["com.docker.docker"]),
        ("orbstack", ["dev.kdrag0n.OrbStack", "dev.kdrag0n.MacVirt"])
    ]
}

/// Observes IOKit power source changes (AC plug/unplug, battery percentage updates) on the main run loop.
final class PowerSourceObserver {
    private var runLoopSource: CFRunLoopSource?
    private let onChange: () -> Void

    init(onChange: @escaping () -> Void) {
        self.onChange = onChange
        let context = Unmanaged.passUnretained(self).toOpaque()
        if let source = IOPSNotificationCreateRunLoopSource({ ctx in
            guard let ctx else { return }
            let observer = Unmanaged<PowerSourceObserver>.fromOpaque(ctx).takeUnretainedValue()
            DispatchQueue.main.async {
                observer.onChange()
            }
        }, context)?.takeRetainedValue() {
            self.runLoopSource = source
            CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)
        }
    }

    deinit {
        if let source = runLoopSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
            runLoopSource = nil
        }
    }
}

/// Watches the Awake state directory for external CLI state updates (e.g., `awake run`, `awake hold`).
/// Watching the parent directory handles Go's atomic rename (`CreateTemp` + `os.Rename`) reliably.
final class StateDirectoryWatcher {
    private let path: String
    private let onChange: () -> Void
    private var fileDescriptor: Int32 = -1
    private var source: DispatchSourceFileSystemObject?
    private var debounceWorkItem: DispatchWorkItem?

    var isWatching: Bool { source != nil }

    init(path: String = SystemMonitor.stateDirectoryPath(), onChange: @escaping () -> Void) {
        self.path = path
        self.onChange = onChange
        startIfAvailable()
    }

    deinit {
        stop()
    }

    func startIfAvailable() {
        guard source == nil else { return }
        let fd = open(path, O_EVTONLY)
        guard fd >= 0 else { return }
        fileDescriptor = fd

        let dispatchSource = DispatchSource.makeFileSystemObjectSource(
            fileDescriptor: fd,
            eventMask: [.write, .rename],
            queue: .main
        )
        dispatchSource.setEventHandler { [weak self] in
            self?.scheduleCallback()
        }
        dispatchSource.setCancelHandler { [weak self] in
            guard let self, self.fileDescriptor >= 0 else { return }
            close(self.fileDescriptor)
            self.fileDescriptor = -1
        }
        self.source = dispatchSource
        dispatchSource.resume()
    }

    func stop() {
        debounceWorkItem?.cancel()
        debounceWorkItem = nil
        if let source {
            self.source = nil
            source.cancel()
        } else if fileDescriptor >= 0 {
            close(fileDescriptor)
            fileDescriptor = -1
        }
    }

    private func scheduleCallback() {
        debounceWorkItem?.cancel()
        let work = DispatchWorkItem { [weak self] in
            self?.onChange()
        }
        debounceWorkItem = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2, execute: work)
    }
}
