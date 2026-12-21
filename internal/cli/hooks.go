package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	claudeHookStartCmd = "awake hold claude-code --ttl 4h"
	claudeHookEndCmd   = "awake release claude-code"
)

func (c *CLI) hooks(_ context.Context, args []string) error {
	if len(args) != 2 || args[1] != "claude-code" {
		return fmt.Errorf("usage: awake hooks install|uninstall|status claude-code")
	}
	settingsPath, err := resolveClaudeSettingsPath()
	if err != nil {
		return err
	}
	switch args[0] {
	case "install":
		return c.installClaudeHooks(settingsPath)
	case "uninstall":
		return c.uninstallClaudeHooks(settingsPath)
	case "status":
		return c.statusClaudeHooks(settingsPath)
	default:
		return fmt.Errorf("usage: awake hooks install|uninstall|status claude-code")
	}
}

func resolveClaudeSettingsPath() (string, error) {
	if override := strings.TrimSpace(os.Getenv("AWAKE_CLAUDE_SETTINGS_PATH")); override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

func readJSONObjectFile(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]any), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return make(map[string]any), true, nil
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, true, fmt.Errorf("parse %s: %w", path, err)
	}
	return root, true, nil
}

func writeJSONObjectAtomic(path string, root map[string]any, backup bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if backup {
		if existing, err := os.ReadFile(path); err == nil {
			if err := os.WriteFile(path+".bak", existing, 0o600); err != nil {
				return fmt.Errorf("write backup %s.bak: %w", path, err)
			}
		}
	}
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func hookListContainsCommand(entries []any, command string) bool {
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		hooks, ok := entry["hooks"].([]any)
		if !ok {
			continue
		}
		for _, hRaw := range hooks {
			h, ok := hRaw.(map[string]any)
			if ok && h["command"] == command {
				return true
			}
		}
	}
	return false
}

func removeCommandFromHookList(entries []any, command string) []any {
	kept := make([]any, 0, len(entries))
	for _, raw := range entries {
		entry, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		hooks, ok := entry["hooks"].([]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		remaining := make([]any, 0, len(hooks))
		for _, hRaw := range hooks {
			h, ok := hRaw.(map[string]any)
			if ok && h["command"] == command {
				continue
			}
			remaining = append(remaining, hRaw)
		}
		if len(remaining) > 0 {
			entry["hooks"] = remaining
			kept = append(kept, entry)
		}
	}
	return kept
}

func (c *CLI) installClaudeHooks(settingsPath string) error {
	root, existed, err := readJSONObjectFile(settingsPath)
	if err != nil {
		return err
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = make(map[string]any)
		root["hooks"] = hooksMap
	}

	ensureEvent := func(eventName, command string) {
		existing, _ := hooksMap[eventName].([]any)
		if hookListContainsCommand(existing, command) {
			return
		}
		entry := map[string]any{
			"hooks": []any{
				map[string]any{"type": "command", "command": command},
			},
		}
		hooksMap[eventName] = append(existing, entry)
	}

	ensureEvent("SessionStart", claudeHookStartCmd)
	ensureEvent("SessionEnd", claudeHookEndCmd)

	if err := writeJSONObjectAtomic(settingsPath, root, existed); err != nil {
		return err
	}
	if existed {
		fmt.Fprintf(c.stdout, "Installed Awake hooks into %s (backup saved at %s.bak)\n", settingsPath, settingsPath)
	} else {
		fmt.Fprintf(c.stdout, "Installed Awake hooks into %s\n", settingsPath)
	}
	return nil
}

func (c *CLI) uninstallClaudeHooks(settingsPath string) error {
	root, existed, err := readJSONObjectFile(settingsPath)
	if err != nil {
		return err
	}
	if !existed {
		fmt.Fprintln(c.stdout, "No Claude Code settings file found; nothing to remove.")
		return nil
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if ok && hooksMap != nil {
		for eventName, cmd := range map[string]string{
			"SessionStart": claudeHookStartCmd,
			"SessionEnd":   claudeHookEndCmd,
		} {
			if existing, ok := hooksMap[eventName].([]any); ok {
				updated := removeCommandFromHookList(existing, cmd)
				if len(updated) == 0 {
					delete(hooksMap, eventName)
				} else {
					hooksMap[eventName] = updated
				}
			}
		}
	}
	if err := writeJSONObjectAtomic(settingsPath, root, true); err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Removed Awake hooks from %s (backup saved at %s.bak)\n", settingsPath, settingsPath)
	return nil
}

func (c *CLI) statusClaudeHooks(settingsPath string) error {
	root, existed, err := readJSONObjectFile(settingsPath)
	if err != nil {
		return err
	}
	installed := false
	if existed {
		if hooksMap, ok := root["hooks"].(map[string]any); ok && hooksMap != nil {
			startList, _ := hooksMap["SessionStart"].([]any)
			endList, _ := hooksMap["SessionEnd"].([]any)
			installed = hookListContainsCommand(startList, claudeHookStartCmd) && hookListContainsCommand(endList, claudeHookEndCmd)
		}
	}
	if installed {
		fmt.Fprintf(c.stdout, "Claude Code hooks: installed (%s)\n", settingsPath)
	} else {
		fmt.Fprintf(c.stdout, "Claude Code hooks: not installed (%s)\n", settingsPath)
		fmt.Fprintln(c.stdout, "  Install with: awake hooks install claude-code")
	}
	fmt.Fprintln(c.stdout, "MCP Server snippet (Cursor / Claude / Antigravity):")
	fmt.Fprintln(c.stdout, `  {"mcpServers": {"awake": {"command": "awake", "args": ["mcp"]}}}`)
	return nil
}
