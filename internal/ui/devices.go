// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"time"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// deviceInactiveAfter matches the inactivity threshold of other Matrix clients.
const deviceInactiveAfter = 90 * 24 * time.Hour

// ownDevicesState is the signed-in device list shared by the Devices settings
// tab and the device details dialog.
type ownDevicesState struct {
	list             *core.Signal[*[]matrix.OwnDeviceInfo]
	loading          *core.Signal[bool]
	err              *core.Signal[string]
	detailsID        *core.Signal[id.DeviceID]
	inactiveExpanded *core.Signal[bool]
	// signOut lists the devices the sign-out dialog is open for.
	signOut *core.Signal[*[]id.DeviceID]
	// signOutVia says how devices are signed out; nil until checked.
	signOutVia *core.Signal[*deviceSignOutVia]
}

// deviceSignOutVia is how this server signs devices out. A nil mgmt means
// the client-server API; otherwise the account management page does it.
type deviceSignOutVia struct {
	mgmt *matrix.AccountManagement
}

// available reports whether Crychic can offer signing devices out.
func (v *deviceSignOutVia) available() bool {
	return v != nil && (v.mgmt == nil || v.mgmt.URI != "")
}

func newOwnDevicesState(cx *core.Scope) ownDevicesState {
	return ownDevicesState{
		list:             core.NewSignal[*[]matrix.OwnDeviceInfo](cx, nil),
		loading:          core.NewSignal(cx, false),
		err:              core.NewSignal(cx, ""),
		detailsID:        core.NewSignal[id.DeviceID](cx, ""),
		inactiveExpanded: core.NewSignal(cx, false),
		signOut:          core.NewSignal[*[]id.DeviceID](cx, nil),
		signOutVia:       core.NewSignal[*deviceSignOutVia](cx, nil),
	}
}

func (a *App) getOwnDevices(ctx context.Context, svc *matrix.Service) ([]matrix.OwnDeviceInfo, error) {
	if a.getOwnDevicesFn != nil {
		return a.getOwnDevicesFn(ctx)
	}
	if svc == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return svc.GetOwnDevices(ctx)
}

func (a *App) ownDeviceTrust(device matrix.OwnDeviceInfo) id.TrustState {
	if !device.IsCurrent || a.matrix == nil {
		return device.TrustState
	}
	a.observeAccountState()
	trust := id.TrustStateUnknownDevice
	a.store.WithRLock(func(st *state.Store) {
		if st.Account.DeviceID == device.DeviceID {
			trust = st.Account.TrustChain.DeviceTrust()
		}
	})
	return trust
}

func (a *App) refreshOwnDevices(cx *core.Scope) {
	d := a.ownDevices
	if d.loading.GetUntracked() {
		return
	}
	d.loading.Set(true)
	d.err.Set("")
	svc := a.matrix
	go func() {
		ctx := context.Background()
		mgmtDone := make(chan struct{})
		var mgmt *matrix.AccountManagement
		var mgmtErr error
		go func() {
			defer close(mgmtDone)
			mgmt, mgmtErr = a.accountManagement(ctx, svc)
		}()
		list, err := a.getOwnDevices(ctx, svc)
		<-mgmtDone
		cx.Post(func() {
			d.loading.Set(false)
			// Without knowing whether the server uses OAuth 2.0, no sign-out is offered.
			if mgmtErr == nil {
				d.signOutVia.Set(&deviceSignOutVia{mgmt: mgmt})
			}
			if err != nil {
				d.err.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			d.list.Set(&list)
		})
	}()
}

func (a *App) accountManagement(ctx context.Context, svc *matrix.Service) (*matrix.AccountManagement, error) {
	if a.accountManagementFn != nil {
		return a.accountManagementFn(ctx)
	}
	if svc == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return svc.AccountManagement(ctx)
}

func (a *App) deleteOwnDevices(ctx context.Context, svc *matrix.Service, deviceIDs []id.DeviceID, auth *uia.Auth) error {
	if a.deleteOwnDevicesFn != nil {
		return a.deleteOwnDevicesFn(ctx, deviceIDs, auth)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.DeleteOwnDevices(ctx, deviceIDs, auth)
}

// beginDeviceSignOut signs out deviceIDs, or every other device when
// deviceIDs is nil. OAuth 2.0 servers do it on their account page.
func (a *App) beginDeviceSignOut(cx *core.Scope, deviceIDs []id.DeviceID) {
	d := a.ownDevices
	via := d.signOutVia.GetUntracked()
	if !via.available() {
		return
	}
	if via.mgmt != nil {
		var target id.DeviceID
		if len(deviceIDs) == 1 {
			target = deviceIDs[0]
		}
		cx.OpenURL(via.mgmt.DeviceURL(target), nil)
		return
	}
	if deviceIDs == nil {
		if p := d.list.GetUntracked(); p != nil {
			for _, dev := range *p {
				if !dev.IsCurrent {
					deviceIDs = append(deviceIDs, dev.DeviceID)
				}
			}
		}
	}
	if len(deviceIDs) > 0 {
		d.signOut.Set(&deviceIDs)
	}
}

func (a *App) renameOwnDevice(ctx context.Context, svc *matrix.Service, deviceID id.DeviceID, name string) error {
	if a.renameOwnDeviceFn != nil {
		return a.renameOwnDeviceFn(ctx, deviceID, name)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.RenameOwnDevice(ctx, deviceID, name)
}

func (a *App) startDeviceVerification(ctx context.Context, svc *matrix.Service) error {
	if a.startDeviceVerificationFn != nil {
		return a.startDeviceVerificationFn(ctx)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.Trust().StartSelfVerification(ctx)
}

// canVerifyOwnDevice reports whether this device can verify dev. Devices
// without encryption keys cannot take part in verification.
func canVerifyOwnDevice(dev matrix.OwnDeviceInfo) bool {
	return !dev.IsCurrent && !dev.Verified && dev.Fingerprint != ""
}

// setOwnDeviceName updates a listed device's name after a rename succeeded.
func (d ownDevicesState) setOwnDeviceName(deviceID id.DeviceID, name string) {
	p := d.list.GetUntracked()
	if p == nil {
		return
	}
	list := slices.Clone(*p)
	for i := range list {
		if list[i].DeviceID == deviceID {
			list[i].DisplayName = name
		}
	}
	d.list.Set(&list)
}

func (d ownDevicesState) signOutIDs() []id.DeviceID {
	if p := d.signOut.Get(); p != nil {
		return *p
	}
	return nil
}

// ownDevice returns the listed device with the given ID.
func (d ownDevicesState) ownDevice(deviceID id.DeviceID) (matrix.OwnDeviceInfo, bool) {
	p := d.list.Get()
	if p == nil || deviceID == "" {
		return matrix.OwnDeviceInfo{}, false
	}
	for _, dev := range *p {
		if dev.DeviceID == deviceID {
			return dev, true
		}
	}
	return matrix.OwnDeviceInfo{}, false
}

type ownDeviceGroups struct {
	current  *matrix.OwnDeviceInfo
	active   []matrix.OwnDeviceInfo
	inactive []matrix.OwnDeviceInfo
}

// groupOwnDevices splits devices into this device, recently active devices
// and devices unused for deviceInactiveAfter. Devices without a last-seen
// time count as active, since nothing shows they are unused. Input order is kept.
func groupOwnDevices(list []matrix.OwnDeviceInfo, now time.Time) ownDeviceGroups {
	var g ownDeviceGroups
	for i := range list {
		dev := list[i]
		switch {
		case dev.IsCurrent:
			g.current = &dev
		case !dev.LastSeen.IsZero() && now.Sub(dev.LastSeen) > deviceInactiveAfter:
			g.inactive = append(g.inactive, dev)
		default:
			g.active = append(g.active, dev)
		}
	}
	return g
}
