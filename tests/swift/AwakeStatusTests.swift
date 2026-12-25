import Foundation

@main
struct AwakeStatusTests {
    static func main() {
        let original = status()
        expect(!StatusUpdatePolicy.shouldPublish(previous: original, next: original), "equal status snapshots must not publish")

        let activeChanged = status(active: true)
        expect(StatusUpdatePolicy.shouldPublish(previous: original, next: activeChanged), "active state changes must publish")

        let batteryChanged = status(batteryGuardEnabled: false)
        expect(StatusUpdatePolicy.shouldPublish(previous: original, next: batteryChanged), "Battery Guard changes must publish")

        let rulesChanged = status(rules: [AwakeStatus.Rule(id: "rule-1", name: "TextEdit", kind: "app", enabled: true)])
        expect(StatusUpdatePolicy.shouldPublish(previous: original, next: rulesChanged), "Automation rule changes must publish")

        expect(StatusUpdatePolicy.shouldPublish(previous: nil, next: original), "the first status snapshot must publish")
        expect(StatusUpdatePolicy.durationSelection(forRemainingSeconds: 1_799) == 1_800, "a newly started 30-minute request must keep the 30-minute selection")
        expect(StatusUpdatePolicy.durationSelection(forRemainingSeconds: 125) == 125, "custom durations must keep their remaining duration")
        expect(StatusUpdatePolicy.durationSelection(forRemainingSeconds: 0) == 0, "expired durations must become indefinite")

        // Status helper properties checks
        let inactiveStatus = status(active: false)
        expect(!inactiveStatus.isManualActive, "empty requests must not be manual active")
        expect(inactiveStatus.activeReasonSummary == "Normal sleep behavior", "inactive reason must report normal sleep behavior")

        let manualStatus = AwakeStatus(
            active: true,
            batterySuppressed: false,
            batteryGuardEnabled: true,
            lidSupportEnabled: false,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(manualStatus.isManualActive, "manual request must report isManualActive")
        expect(manualStatus.activeReasonSummary == "Manual On", "manual active reason must match lease reason")

        let snoozedStatus = AwakeStatus(
            active: false,
            batterySuppressed: false,
            batteryGuardEnabled: true,
            lidSupportEnabled: false,
            snoozedUntil: Date().addingTimeInterval(1800),
            requests: [],
            rules: [],
            recoveryPending: false
        )
        expect(snoozedStatus.isSnoozed, "future snoozedUntil must be snoozed")
        expect(snoozedStatus.activeReasonSummary == "Automations snoozed", "snoozed reason must be reported")

        let snoozedWithActiveRequest = AwakeStatus(
            active: true,
            batterySuppressed: false,
            batteryGuardEnabled: true,
            lidSupportEnabled: true,
            snoozedUntil: Date().addingTimeInterval(1800),
            requests: [AwakeStatus.Lease(id: "cmd-1", source: "command", reason: "Long Running Build", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(snoozedWithActiveRequest.isSnoozed, "future snoozedUntil must be snoozed")
        expect(snoozedWithActiveRequest.activeReasonSummary == "Long Running Build", "active request reason must take precedence over snoozed automations")
        expect(snoozedWithActiveRequest.lidSupportEnabled, "lidSupportEnabled must be true when set")

        let suppressedStatus = AwakeStatus(
            active: false,
            batterySuppressed: true,
            batteryGuardEnabled: true,
            lidSupportEnabled: false,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(suppressedStatus.activeReasonSummary == "Paused by Battery Guard", "battery suppressed status must be reported")

        let clamshellTimedOutStatus = AwakeStatus(
            active: false,
            batterySuppressed: false,
            clamshellTimedOut: true,
            batteryGuardEnabled: true,
            lidSupportEnabled: true,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(clamshellTimedOutStatus.activeReasonSummary == "Paused by Backpack Clamshell limit (2h)", "backpack clamshell timeout must be reported")
        expect(clamshellTimedOutStatus.clamshellTimedOut == true, "clamshellTimedOut must be preserved")

        let sessionLidStatus = AwakeStatus(
            active: true,
            batterySuppressed: false,
            batteryGuardEnabled: true,
            lidSupportEnabled: false,
            lidSessionActive: true,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil, lidSupport: true)],
            rules: [],
            recoveryPending: false
        )
        expect(sessionLidStatus.isLidSessionActive, "isLidSessionActive must be true when lidSessionActive is true and persistent lidSupportEnabled is false")

        let persistentLidStatus = AwakeStatus(
            active: true,
            batterySuppressed: false,
            batteryGuardEnabled: true,
            lidSupportEnabled: true,
            lidSessionActive: true,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil, lidSupport: true)],
            rules: [],
            recoveryPending: false
        )
        expect(!persistentLidStatus.isLidSessionActive, "isLidSessionActive must be false when persistent lidSupportEnabled is already true")

        let thermalSuppressedStatus = AwakeStatus(
            active: false,
            batterySuppressed: false,
            thermalSuppressed: true,
            batteryGuardEnabled: true,
            lidSupportEnabled: false,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(thermalSuppressedStatus.isThermalSuppressed, "isThermalSuppressed must be true")
        expect(thermalSuppressedStatus.isPausedByGuard, "isPausedByGuard must include thermal suppression")
        expect(thermalSuppressedStatus.activeReasonSummary == "Paused by Thermal Guard", "thermal guard reason must be reported")

        // Adaptive polling intervals
        expect(StatusUpdatePolicy.refreshInterval(status: inactiveStatus, isPopoverOpen: true) == 5.0, "open popover must refresh every 5s")
        expect(StatusUpdatePolicy.refreshInterval(status: inactiveStatus, isPopoverOpen: false) == 60.0, "idle closed popover must back off to 60s")
        expect(StatusUpdatePolicy.refreshInterval(status: manualStatus, isPopoverOpen: false) == 15.0, "active closed popover without process rules must poll every 15s")
        let workRuleStatus = status(rules: [AwakeStatus.Rule(id: "p1", name: "Agent", kind: "work_process", enabled: true)])
        expect(StatusUpdatePolicy.refreshInterval(status: workRuleStatus, isPopoverOpen: false) == 5.0, "enabled work_process rule must poll every 5s")

        // Configurable guard thresholds & timeout formatting
        expect(AwakeStatus.formatTimeoutMinutes(0) == "Unlimited", "0 minutes must format as Unlimited")
        expect(AwakeStatus.formatTimeoutMinutes(30) == "30m", "30 minutes must format as 30m")
        expect(AwakeStatus.formatTimeoutMinutes(60) == "1h", "60 minutes must format as 1h")
        expect(AwakeStatus.formatTimeoutMinutes(240) == "4h", "240 minutes must format as 4h")

        let customGuardStatus = AwakeStatus(
            active: false,
            batterySuppressed: false,
            clamshellTimedOut: true,
            batteryGuardEnabled: true,
            batteryGuardThreshold: 35,
            lidSupportEnabled: true,
            clamshellTimeoutMinutes: 60,
            snoozedUntil: nil,
            requests: [AwakeStatus.Lease(id: "manual", source: "manual", reason: "Manual On", expiresAt: nil)],
            rules: [],
            recoveryPending: false
        )
        expect(customGuardStatus.effectiveBatteryGuardThreshold == 35, "custom battery threshold must be preserved")
        expect(customGuardStatus.effectiveClamshellTimeoutMinutes == 60, "custom clamshell timeout must be preserved")
        expect(customGuardStatus.activeReasonSummary == "Paused by Backpack Clamshell limit (1h)", "clamshell timeout summary must reflect configured limit")

        print("AwakeStatusTests: all checks passed")
    }

    private static func status(
        active: Bool = false,
        batteryGuardEnabled: Bool = true,
        rules: [AwakeStatus.Rule] = []
    ) -> AwakeStatus {
        AwakeStatus(
            active: active,
            batterySuppressed: false,
            batteryGuardEnabled: batteryGuardEnabled,
            lidSupportEnabled: false,
            snoozedUntil: nil,
            requests: [],
            rules: rules,
            recoveryPending: false
        )
    }

    private static func expect(_ condition: Bool, _ message: String) {
        guard condition else { fatalError(message) }
    }
}
