# Recovery Guide

Awake is designed to restore macOS sleep settings automatically whenever tasks finish, when you quit the app, or when Battery Guard, Thermal Guard, or the Backpack Clamshell timeout triggers.

However, if Awake is terminated abruptly (`kill -9`, kernel panic, or sudden power loss) while **Lid-Closed Mode** (`pmset -a disablesleep 1`) is active, cleanup handlers cannot run until the next launch.

## 1. Automatic Recovery (Normal Path)

1. Reopen **Awake.app** or run any CLI command (for example, `awake status`).
2. Awake checks its durable recovery journal in `~/.config/awake/state.json` and automatically restores `SleepDisabled` to the original value captured before Awake changed it.
3. If the menu bar popover shows a **Recovery** banner, click **Restore** (equivalent to running `awake recover`).

## 2. CLI Recovery

```bash
awake recover
awake status
```

If Awake detects that another tool or user changed `SleepDisabled` externally, it preserves that external value rather than overwriting it silently.

## 3. Manual macOS Recovery (Last Resort)

If you uninstalled Awake or want to reset macOS sleep settings directly without using Awake:

1. Check the current macOS sleep setting:
   ```bash
   pmset -g | grep SleepDisabled
   ```
2. Re-enable normal macOS sleep:
   ```bash
   sudo pmset -a disablesleep 0
   ```
3. Check for any lingering power assertions:
   ```bash
   pmset -g assertions
   ```
4. If you want to revoke Awake's narrow sudoers rule completely:
   ```bash
   sudo rm -f /etc/sudoers.d/awake
   sudo visudo -c
   ```
