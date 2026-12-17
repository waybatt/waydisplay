//go:build windows

package main

import (
	"fmt"
	"sync"

	"github.com/openstadia/go-vigem"
	"github.com/openstadia/go-vigem/x360"
)

var (
	virtualPad       *x360.Gamepad
	virtualPadClient *vigem.ClientImpl
	virtualPadMu     sync.Mutex
)

func initVirtualGamepad() (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("ViGEmClient yuklenemedi: %v", recovered)
		}
	}()
	virtualPadClient = vigem.NewClient()
	virtualPad = x360.NewGamepad(virtualPadClient)
	virtualPad.Connect()
	if !vigem.TargetIsAttached(virtualPad.NativeHandle) {
		return fmt.Errorf("ViGEmBus aygitina sanal kontrolcu eklenemedi; ViGEmBus surucusunu onarip bilgisayari yeniden baslatin")
	}
	return nil
}

func updateVirtualGamepad(buttons uint16, lt, rt uint8, lx, ly, rx, ry int16) error {
	virtualPadMu.Lock()
	defer virtualPadMu.Unlock()
	if virtualPad == nil {
		return fmt.Errorf("sanal kontrolcu hazir degil; ViGEmClient/ViGEmBus kontrol edin")
	}
	virtualPad.Reset()
	for _, button := range []uint16{
		x360.XUSB_GAMEPAD_DPAD_UP, x360.XUSB_GAMEPAD_DPAD_DOWN,
		x360.XUSB_GAMEPAD_DPAD_LEFT, x360.XUSB_GAMEPAD_DPAD_RIGHT,
		x360.XUSB_GAMEPAD_START, x360.XUSB_GAMEPAD_BACK,
		x360.XUSB_GAMEPAD_LEFT_THUMB, x360.XUSB_GAMEPAD_RIGHT_THUMB,
		x360.XUSB_GAMEPAD_LEFT_SHOULDER, x360.XUSB_GAMEPAD_RIGHT_SHOULDER,
		x360.XUSB_GAMEPAD_A, x360.XUSB_GAMEPAD_B, x360.XUSB_GAMEPAD_X, x360.XUSB_GAMEPAD_Y,
	} {
		if buttons&button != 0 {
			virtualPad.PressButton(button)
		}
	}
	virtualPad.LeftTrigger(lt)
	virtualPad.RightTrigger(rt)
	virtualPad.LeftJoystick(lx, ly)
	virtualPad.RightJoystick(rx, ry)
	virtualPad.Update()
	return nil
}
