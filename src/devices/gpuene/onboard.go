package gpuene

// Onboard effects: instead of rendering an animation in software and streaming every
// frame over the (slow) NVIDIA i2c adapter, put the ENE chip into one of its own effect
// modes once and let it animate by itself.
//
// Register sequence, from OpenRGB's ENESMBusController::SetMode / SetDirect and
// RGBController_ENESMBus::DeviceUpdateMode (Controllers/ENESMBusController):
//   hardware effect: 0x8021 = mode, 0x8022 = speed, 0x8023 = direction, 0x80A0 = 0x01,
//                    then 0x8020 = 0x00, 0x80A0 = 0x01
//   back to direct:  0x8020 = 0x01, 0x80A0 = 0x01   (same as Init always did)
// Only modes that need no effect colors are used, so the effect-color registers
// (ENE_REG_COLORS_EFFECT_V2, 0x8160) are never written.

import (
	"OpenLinkHub/src/common"
	"OpenLinkHub/src/logger"
)

// defaultOnboardEffects is the setting used when a profile has no OnboardEffects field.
const defaultOnboardEffects = true

// ENE effect modes (ENE_MODE_* in OpenRGB's ENESMBusController.h).
const (
	eneModeOff                    byte = 0
	eneModeStatic                 byte = 1
	eneModeBreathing              byte = 2
	eneModeFlashing               byte = 3
	eneModeSpectrumCycle          byte = 4
	eneModeRainbow                byte = 5
	eneModeSpectrumCycleBreathing byte = 6
	eneModeChaseFade              byte = 7
	eneModeSpectrumCycleChaseFade byte = 8
	eneModeChase                  byte = 9
	eneModeSpectrumCycleChase     byte = 10
	eneModeSpectrumCycleWave      byte = 11
	eneModeChaseRainbowPulse      byte = 12
	eneModeRandomFlicker          byte = 13
	eneSpeedFastest               byte = 0x00
	eneSpeedSlowest               byte = 0x04
	eneDirectionForward           byte = 0x00
	onboardRainbowMode                 = eneModeRainbow // what the rainbow-like profiles run as
)

// onboardModes maps an OpenLinkHub RGB profile to the chip's own effect. Profiles not
// listed here (and "static"/"off", which are a single direct write anyway) keep using
// the software renderer. Every mode here is color-less in OpenRGB (MODE_COLORS_NONE or
// the spectrum variant of a colored mode), so no effect-color registers are needed.
var onboardModes = map[string]byte{
	"rainbow":       onboardRainbowMode,
	"spiralrainbow": onboardRainbowMode,
	"pastelrainbow": onboardRainbowMode,
	"watercolor":    onboardRainbowMode,
	"colorpulse":    eneModeSpectrumCycleBreathing,
	"colorshift":    eneModeSpectrumCycle,
	"flickering":    eneModeRandomFlicker,
}

// onboardSpeed maps an OpenLinkHub speed (seconds per cycle, 0.1-10; bigger is slower)
// to the chip's 5 speed steps (0x00 fastest .. 0x04 slowest).
func onboardSpeed(speed float64) byte {
	speed = common.FClamp(speed, 0.1, 10)
	switch {
	case speed < 1:
		return eneSpeedFastest
	case speed < 3:
		return 0x01
	case speed < 5:
		return 0x02
	case speed < 8:
		return 0x03
	default:
		return eneSpeedSlowest
	}
}

// OnboardEffectsEnabled reports whether onboard effects are on for this device.
func (d *Device) OnboardEffectsEnabled() bool {
	if d.DeviceProfile == nil || d.DeviceProfile.OnboardEffects == nil {
		return defaultOnboardEffects
	}
	return *d.DeviceProfile.OnboardEffects
}

// SetOnboardEffects turns onboard effects on or off and re-applies the current profile.
func (d *Device) SetOnboardEffects(enabled bool) uint8 {
	if d.DeviceProfile == nil {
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

// setDirectMode puts the chip in direct-color mode (the mode software rendering needs).
func (d *Device) setDirectMode() {
	_ = d.eneWriteByte(regDirect, 1)
	_ = d.eneWriteByte(regApply, applyVal)
	d.hwEffect = false
}

// applyOnboardEffect writes the chip's own effect for the current profile, if onboard
// effects are on and the profile has one. Returns false when software rendering is needed.
func (d *Device) applyOnboardEffect() bool {
	if !d.OnboardEffectsEnabled() || d.DeviceProfile == nil || d.DeviceProfile.RgbOff {
		return false
	}
	// Brightness 0 means dark: a single direct black write does that without a loop.
	if d.DeviceProfile.BrightnessSlider != nil && *d.DeviceProfile.BrightnessSlider == 0 {
		return false
	}

	rgbName := d.RgbDevices[0].RGB
	mode, ok := onboardModes[rgbName]
	if !ok {
		return false
	}

	speed := 4.0
	if profile := d.GetRgbProfile(rgbName); profile != nil {
		speed = profile.Speed
	}
	if o := d.getRgbOverride(0, 0); o != nil && o.Enabled {
		speed = o.RgbModeSpeed
	}
	hwSpeed := onboardSpeed(speed)

	writes := []struct {
		reg uint16
		val byte
	}{
		{regMode, mode},
		{regSpeed, hwSpeed},
		{regDirection, eneDirectionForward},
		{regApply, applyVal},
		{regDirect, 0},
		{regApply, applyVal},
	}
	// Mark first: if a write fails part-way, setDeviceColor re-asserts direct mode.
	d.hwEffect = true
	for _, w := range writes {
		if err := d.eneWriteByte(w.reg, w.val); err != nil {
			logger.Log(logger.Fields{"error": err, "serial": d.Serial, "reg": w.reg}).Warn("Unable to set ENE onboard effect; using software rendering")
			return false
		}
	}

	logger.Log(logger.Fields{"serial": d.Serial, "profile": rgbName, "mode": mode, "speed": hwSpeed}).Info("ENE GPU running onboard effect")
	return true
}
