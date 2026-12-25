# Privacy Policy

Awake is a 100% local, offline macOS utility.

## What Awake Never Does
- **No network requests:** Awake does not connect to the internet, phone home, check for updates remotely, or contact any third-party service.
- **No telemetry or analytics:** Awake collects zero usage metrics, crash reports, device identifiers, or personal data.
- **No accounts or cloud sync:** All rules, settings, and state remain exclusively on your Mac.

## Local Data Stored on Your Mac
Awake stores only the minimal state required to coordinate sleep assertions and automation rules locally under your user account:
- `~/.config/awake/state.json` (permissions `0600`, inside `0700` directory): active leases, configured automation rules, guard thresholds, and the `SleepDisabled` recovery journal.
- `~/Library/Preferences/com.most-too.Awake.plist`: UI preferences (such as login-item toggle and closed-lid prompt preference).
- Optional `~/Library/LaunchAgents/app.awake.launcher.plist`: created only if you enable **Start Awake at Login**.
- Optional `/etc/sudoers.d/awake`: created only if you opt into **Keep Running With Lid Closed**, scoped strictly to `/usr/bin/pmset -a disablesleep 0` and `/usr/bin/pmset -a disablesleep 1`.

## Local Process & App Inspection
When automation rules are enabled, Awake inspects running application bundle identifiers (`NSWorkspace`), power/lid state (`IOKit`), and (only when a Smart Activity / process rule is enabled) local process CPU usage (`ps`). This information is evaluated strictly in memory on your Mac and is never transmitted anywhere.

## Removing All Data
Run `make uninstall` from the repository, or remove `~/.config/awake`, `~/Library/Preferences/com.most-too.Awake.plist`, `~/Library/LaunchAgents/app.awake.launcher.plist`, and `/etc/sudoers.d/awake`.
