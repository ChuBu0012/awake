import Foundation

struct AwakeStatus: Decodable, Equatable {
    struct Lease: Decodable, Equatable {
        let id: String
        let source: String
        let reason: String
        let expiresAt: Date?
        let lidSupport: Bool?

        init(id: String, source: String, reason: String, expiresAt: Date?, lidSupport: Bool? = nil) {
            self.id = id
            self.source = source
            self.reason = reason
            self.expiresAt = expiresAt
            self.lidSupport = lidSupport
        }

        enum CodingKeys: String, CodingKey {
            case id, source, reason
            case expiresAt = "expires_at"
            case lidSupport = "lid_support"
        }
    }

    struct Rule: Decodable, Equatable {
        let id: String
        let name: String
        let kind: String
        let enabled: Bool
        let bundleID: String?
        let appPath: String?
        let processNames: [String]?
        let smartActive: Bool?
        let active: Bool?
        let appOpen: Bool?

        init(
            id: String,
            name: String,
            kind: String,
            enabled: Bool,
            bundleID: String? = nil,
            appPath: String? = nil,
            processNames: [String]? = nil,
            smartActive: Bool? = nil,
            active: Bool? = nil,
            appOpen: Bool? = nil
        ) {
            self.id = id
            self.name = name
            self.kind = kind
            self.enabled = enabled
            self.bundleID = bundleID
            self.appPath = appPath
            self.processNames = processNames
            self.smartActive = smartActive
            self.active = active
            self.appOpen = appOpen
        }

        enum CodingKeys: String, CodingKey {
            case id, name, kind, enabled, active
            case bundleID = "bundle_id"
            case appPath = "app_path"
            case processNames = "process_names"
            case smartActive = "smart_active"
            case appOpen = "app_open"
        }
    }

    let active: Bool
    let batterySuppressed: Bool
    let clamshellTimedOut: Bool?
    let thermalSuppressed: Bool?
    let batteryGuardEnabled: Bool
    let batteryGuardThreshold: Int?
    let lidSupportEnabled: Bool
    let lidSessionActive: Bool?
    let displayAwakeEnabled: Bool?
    let automationsACOnly: Bool?
    let clamshellTimeoutMinutes: Int?
    let snoozedUntil: Date?
    let requests: [Lease]
    let rules: [Rule]
    let recoveryPending: Bool
    let recoveryWarning: String?

    init(
        active: Bool,
        batterySuppressed: Bool,
        clamshellTimedOut: Bool? = nil,
        thermalSuppressed: Bool? = nil,
        batteryGuardEnabled: Bool,
        batteryGuardThreshold: Int? = nil,
        lidSupportEnabled: Bool,
        lidSessionActive: Bool? = nil,
        displayAwakeEnabled: Bool? = nil,
        automationsACOnly: Bool? = nil,
        clamshellTimeoutMinutes: Int? = nil,
        snoozedUntil: Date?,
        requests: [Lease],
        rules: [Rule],
        recoveryPending: Bool,
        recoveryWarning: String? = nil
    ) {
        self.active = active
        self.batterySuppressed = batterySuppressed
        self.clamshellTimedOut = clamshellTimedOut
        self.thermalSuppressed = thermalSuppressed
        self.batteryGuardEnabled = batteryGuardEnabled
        self.batteryGuardThreshold = batteryGuardThreshold
        self.lidSupportEnabled = lidSupportEnabled
        self.lidSessionActive = lidSessionActive
        self.displayAwakeEnabled = displayAwakeEnabled
        self.automationsACOnly = automationsACOnly
        self.clamshellTimeoutMinutes = clamshellTimeoutMinutes
        self.snoozedUntil = snoozedUntil
        self.requests = requests
        self.rules = rules
        self.recoveryPending = recoveryPending
        self.recoveryWarning = recoveryWarning
    }

    enum CodingKeys: String, CodingKey {
        case active, requests, rules
        case batterySuppressed = "battery_suppressed"
        case clamshellTimedOut = "clamshell_timed_out"
        case thermalSuppressed = "thermal_suppressed"
        case batteryGuardEnabled = "battery_guard_enabled"
        case batteryGuardThreshold = "battery_guard_threshold"
        case lidSupportEnabled = "lid_support_enabled"
        case lidSessionActive = "lid_session_active"
        case displayAwakeEnabled = "display_awake_enabled"
        case automationsACOnly = "automations_ac_only"
        case clamshellTimeoutMinutes = "clamshell_timeout_minutes"
        case snoozedUntil = "snoozed_until"
        case recoveryPending = "recovery_pending"
        case recoveryWarning = "recovery_warning"
    }

    var isSnoozed: Bool {
        guard let snoozedUntil = snoozedUntil else { return false }
        return snoozedUntil > Date()
    }

    var manualLease: Lease? {
        requests.first(where: { $0.source == "manual" })
    }

    var isManualActive: Bool {
        manualLease != nil
    }

    var isLidSessionActive: Bool {
        !lidSupportEnabled && (lidSessionActive == true || manualLease?.lidSupport == true)
    }

    var isThermalSuppressed: Bool {
        thermalSuppressed == true
    }

    var isPausedByGuard: Bool {
        isThermalSuppressed || batterySuppressed || clamshellTimedOut == true
    }

    var hasEnabledRules: Bool {
        rules.contains(where: \.enabled)
    }

    var hasEnabledWorkProcessRule: Bool {
        rules.contains { $0.enabled && $0.kind == "work_process" }
    }

    var effectiveBatteryGuardThreshold: Int {
        batteryGuardThreshold ?? 20
    }

    var effectiveClamshellTimeoutMinutes: Int {
        clamshellTimeoutMinutes ?? 120
    }

    var formattedClamshellTimeout: String {
        Self.formatTimeoutMinutes(effectiveClamshellTimeoutMinutes)
    }

    static func formatTimeoutMinutes(_ minutes: Int) -> String {
        if minutes <= 0 {
            return "Unlimited"
        }
        if minutes % 60 == 0 {
            return "\(minutes / 60)h"
        }
        return "\(minutes)m"
    }

    var activeReasonSummary: String {
        if isThermalSuppressed {
            return "Paused by Thermal Guard"
        }
        if batterySuppressed {
            return "Paused by Battery Guard"
        }
        if clamshellTimedOut == true {
            return "Paused by Backpack Clamshell limit (\(formattedClamshellTimeout))"
        }
        let reasons = requests.map(\.reason).filter { !$0.isEmpty }
        if !reasons.isEmpty {
            return reasons.joined(separator: ", ")
        }
        if isSnoozed {
            return "Automations snoozed"
        }
        if recoveryPending {
            return "A sleep setting needs recovery"
        }
        return active ? "Awake is preventing sleep" : "Normal sleep behavior"
    }
}

enum StatusUpdatePolicy {
    private static let presetDurations = [1_800, 3_600, 7_200, 14_400, 28_800]

    static func shouldPublish(previous: AwakeStatus?, next: AwakeStatus) -> Bool {
        previous != next
    }

    static func durationSelection(forRemainingSeconds remaining: Int) -> Int {
        guard remaining > 0 else { return 0 }
        guard let preset = presetDurations.min(by: { abs($0 - remaining) < abs($1 - remaining) }),
              abs(preset - remaining) <= 60 else {
            return remaining
        }
        return preset
    }

    static func refreshInterval(status: AwakeStatus?, isPopoverOpen: Bool) -> TimeInterval {
        if isPopoverOpen {
            return 5.0
        }
        guard let status else {
            return 15.0
        }
        if status.hasEnabledWorkProcessRule {
            return 5.0
        }
        if status.active || status.isPausedByGuard || status.recoveryPending {
            return 15.0
        }
        return 60.0
    }
}
