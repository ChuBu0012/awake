package platform

// Capabilities describes what power-management features the current OS adapter supports.
type Capabilities struct {
	OS                    string `json:"os"`
	IdleEngine            string `json:"idle_engine"`
	LidSupportSupported   bool   `json:"lid_support_supported"`
	LidSupportMethod      string `json:"lid_support_method,omitempty"`
	BatterySupported      bool   `json:"battery_supported"`
	DisplayAwakeSupported bool   `json:"display_awake_supported"`
}

// CapabilityProvider may be implemented by platform adapters to expose OS capabilities.
type CapabilityProvider interface {
	Capabilities() Capabilities
}
