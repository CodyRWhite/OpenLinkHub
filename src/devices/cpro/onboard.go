package cpro

// Onboard effects: instead of streaming every animation frame, store the current lighting
// in the controller as hardware effects (the same commitHardwareLighting sequence used on
// shutdown and by the Save button) and let the controller animate by itself.
//
// Off by default on the Commander PRO: every change (profile, brightness slider step)
// re-runs the full commit, ending in 0x33 0xff, and hardwareModeFor only approximates most
// profiles (e.g. "arc" runs as Rainbow Wave, speed is always medium).

// cproDefaultOnboardEffects is the setting used when a profile has no OnboardEffects field.
const cproDefaultOnboardEffects = false

// OnboardEffectsEnabled reports whether onboard effects are on for this controller.
func (d *Device) OnboardEffectsEnabled() bool {
	if d.DeviceProfile == nil || d.DeviceProfile.OnboardEffects == nil {
		return cproDefaultOnboardEffects
	}
	return *d.DeviceProfile.OnboardEffects
}

// SetOnboardEffects turns onboard effects on or off and re-applies the current lighting.
func (d *Device) SetOnboardEffects(enabled bool) uint8 {
	if d.DeviceProfile == nil || d.Exit {
		return 0
	}
	d.DeviceProfile.OnboardEffects = &enabled
	d.saveDeviceProfile()

	for i := 0; i < len(d.DeviceProfile.ExternalHubs); i++ {
		if d.activeRgb[i] != nil {
			d.activeRgb[i].Exit <- true
			d.activeRgb[i] = nil
		}
	}
	d.setDeviceColor(true)
	return 1
}

// applyOnboardEffects commits the current lighting as hardware effects when onboard effects
// are on and something would otherwise need the software render loop. All-static lighting is
// a single software write already, so it stays in software. Returns false when software
// rendering is needed.
func (d *Device) applyOnboardEffects() bool {
	if !d.OnboardEffectsEnabled() || d.DeviceProfile == nil || d.Exit {
		return false
	}
	if d.DeviceProfile.OpenRGBIntegration || d.DeviceProfile.RGBCluster || d.DeviceProfile.RgbOff {
		return false
	}

	animated := false
	for _, device := range d.Devices {
		if device.LedChannels > 0 && device.RGB != "static" {
			animated = true
			break
		}
	}
	if !animated {
		return false
	}

	// Mark first: if the commit fails part-way, setDeviceColor hands the ports back to
	// software (setColorEndpoint) before writing colors.
	d.hwLightingActive = true
	d.deviceLock.Lock()
	ports := d.commitHardwareLighting()
	d.deviceLock.Unlock()
	return ports > 0
}
