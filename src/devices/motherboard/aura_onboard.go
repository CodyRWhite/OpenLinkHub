package motherboard

// Onboard effects for the Aura USB logo: instead of streaming every animation frame, put
// the chip into one of its own effect modes once and let it animate by itself.
//
// Commands (65-byte reports, 0xEC prefix), from OpenRGB's AuraMainboardController::SendEffect
// / SendCommit (Controllers/AsusAuraUSBController/AsusAuraUSBController) and the Direct
// sequence this driver has always sent at init:
//   onboard effect: 0x35 ch 0x00 0x00 mode  for ch = 0, 1, 2   then 0x3F 0x55
//   back to direct: 0x52 0x53 0x00 0x01, 0x35 ch 0x00 0x00 0xFF for ch = 0, 1, 2, 0x3F 0x55
// The effect is sent to the same three effect channels the Direct sequence uses, so no
// channel is written that init didn't already write. Only color-less modes are used, so
// the effect-color command (0x36) is never sent. Aura USB mainboard effects have no speed
// setting in OpenRGB, so speed is not sent.

import (
	"OpenLinkHub/src/logger"
)

// auraDefaultOnboardEffects is the setting used when a profile has no OnboardEffects field.
const auraDefaultOnboardEffects = true

// Aura effect modes (AURA_MODE_* in OpenRGB's AsusAuraUSBController.h).
const (
	auraModeOff                    byte = 0
	auraModeStatic                 byte = 1
	auraModeBreathing              byte = 2
	auraModeFlashing               byte = 3
	auraModeSpectrumCycle          byte = 4
	auraModeRainbow                byte = 5
	auraModeSpectrumCycleBreathing byte = 6
	auraModeRandomFlicker          byte = 13
	auraOnboardRainbowMode              = auraModeRainbow // what the rainbow-like profiles run as
)

// auraEffectChannels are the effect channels the Direct sequence has always covered.
var auraEffectChannels = []byte{0x00, 0x01, 0x02}

// auraOnboardModes maps an OpenLinkHub RGB profile to the chip's own effect. Profiles not
// listed here (and "static"/"off", which are a single direct write anyway) keep using the
// software renderer. All of these are MODE_COLORS_NONE in OpenRGB.
var auraOnboardModes = map[string]byte{
	"rainbow":       auraOnboardRainbowMode,
	"spiralrainbow": auraOnboardRainbowMode,
	"pastelrainbow": auraOnboardRainbowMode,
	"watercolor":    auraOnboardRainbowMode,
	"colorpulse":    auraModeSpectrumCycleBreathing,
	"colorshift":    auraModeSpectrumCycle,
	"flickering":    auraModeRandomFlicker,
}

// OnboardEffectsEnabled reports whether onboard effects are on for the Aura logo.
func (d *Device) OnboardEffectsEnabled() bool {
	if d.DeviceProfile == nil || d.DeviceProfile.OnboardEffects == nil {
		return auraDefaultOnboardEffects
	}
	return *d.DeviceProfile.OnboardEffects
}

// SetOnboardEffects turns onboard effects on or off and re-applies the current profile.
func (d *Device) SetOnboardEffects(enabled bool) uint8 {
	if d.DeviceProfile == nil || d.auraDev == nil {
		return 0
	}
	d.DeviceProfile.OnboardEffects = &enabled
	d.saveDeviceProfile()

	if d.activeRgb != nil {
		d.activeRgb.Exit <- true
		d.activeRgb = nil
	}
	d.setDeviceColor()
	return 1
}

// auraSetDirectMode asserts software control and Direct mode on every effect channel, then
// commits. The chip remembers its last committed mode across reboots and silently ignores
// direct writes while in a hardware effect, so this runs on every init and whenever the
// driver leaves an onboard effect.
func (d *Device) auraSetDirectMode() {
	_, _ = d.auraTransfer(auraCmdControl, []byte{0x53, 0x00, 0x01}, false)
	for _, channel := range auraEffectChannels {
		_, _ = d.auraTransfer(auraCmdSetEffect, []byte{channel, 0x00, 0x00, auraModeDirect}, false)
	}
	_, _ = d.auraTransfer(auraCmdCommit, []byte{0x55}, false)
	d.auraHwEffect = false
}

// auraApplyOnboardEffect sets the chip's own effect for the current profile, if onboard
// effects are on and the profile has one. Returns false when software rendering is needed.
func (d *Device) auraApplyOnboardEffect() bool {
	if d.auraDev == nil || !d.OnboardEffectsEnabled() {
		return false
	}
	if d.DeviceProfile != nil {
		if d.DeviceProfile.RgbOff {
			return false
		}
		// Brightness 0 means dark: a single direct black write does that without a loop.
		if d.DeviceProfile.BrightnessSlider != nil && *d.DeviceProfile.BrightnessSlider == 0 {
			return false
		}
	}

	rgbName := d.RgbDevices[0].RGB
	mode, ok := auraOnboardModes[rgbName]
	if !ok {
		return false
	}

	// Mark first: if a write fails part-way, setDeviceColor re-asserts Direct mode.
	d.auraHwEffect = true
	for _, channel := range auraEffectChannels {
		if _, err := d.auraTransfer(auraCmdSetEffect, []byte{channel, 0x00, 0x00, mode}, false); err != nil {
			logger.Log(logger.Fields{"error": err, "serial": d.Serial}).Warn("Unable to set Aura onboard effect; using software rendering")
			return false
		}
	}
	if _, err := d.auraTransfer(auraCmdCommit, []byte{0x55}, false); err != nil {
		logger.Log(logger.Fields{"error": err, "serial": d.Serial}).Warn("Unable to commit Aura onboard effect; using software rendering")
		return false
	}

	logger.Log(logger.Fields{"serial": d.Serial, "profile": rgbName, "mode": mode}).Info("Aura logo running onboard effect")
	return true
}
