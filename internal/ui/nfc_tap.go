// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/nfc"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/trust"
	"crychic/internal/nfcverify"
	"crychic/internal/state"
)

type nfcTapPhase uint8

const (
	nfcPhaseReady nfcTapPhase = iota
	nfcPhaseExchanging
	nfcPhaseDisabled
	nfcPhaseUnsupported
)

func (a *App) nfcSupported(cx *core.Scope) bool {
	if a.nfcSupportedOverride != nil {
		return a.nfcSupportedOverride(cx)
	}
	return nfc.Supported(cx)
}

func (a *App) openNFCTap() {
	if a.nfcTapOpen != nil {
		a.nfcTapOpen.Set(true)
	}
}

func (a *App) handleNFCTapResult(cx *core.Scope, res nfcverify.ExchangeResult) {
	mobile.PlayHaptic(cx, mobile.HapticSuccess)
	a.nfcTapOpen.Set(false)

	peerUID := id.UserID(res.Peer.UserID)
	peerDevID := id.DeviceID(res.Peer.DeviceID)
	if peerUID == "" {
		return
	}
	if a.isSelfUser(peerUID) {
		a.showToast(locales.NfcTapSameAccount(cx))
		return
	}

	// Open the peer's user card immediately without waiting for network calls.
	a.openUserDetails(cx, peerUID, "")

	svc := a.matrix
	if svc == nil {
		return
	}

	// 1. Ensure direct chat in the background (Reader initiates, HCE accepts)
	// without navigating away from the user card.
	initiateDM := res.Role == nfcverify.RoleReader
	go func() {
		if err := svc.EnsureNFCDM(context.Background(), peerUID, initiateDM); err != nil {
			cx.Post(func() {
				a.showErrorToast(err, locales.DetailsStartDMFailed(cx, formatMatrixError(locales.For(cx), err)))
			})
		}
	}()

	// 2. Cross-sign the peer's master key in parallel in the background.
	go func() {
		err := svc.VerifyUserByNFC(context.Background(), peerUID, peerDevID, res.Peer.DeviceKey, res.Peer.MasterKey)
		cx.Post(func() {
			switch {
			case err == nil:
				if a.userEncRefresh != nil {
					a.userEncRefresh.Set(a.userEncRefresh.GetUntracked() + 1)
				}
				a.showToast(locales.NfcTapVerified(cx, string(peerUID)))
			case errors.Is(err, trust.ErrNFCSelfTap):
				a.showToast(locales.NfcTapSameAccount(cx))
			case errors.Is(err, trust.ErrVerifyOwnDeviceFirst):
				a.showToast(locales.NfcTapVerifyOwnFirst(cx, string(peerUID)))
			case errors.Is(err, trust.ErrVerifyNoIdentity):
				a.showToast(locales.NfcTapPeerNoCrossSigning(cx, string(peerUID)))
			case errors.Is(err, trust.ErrNFCPeerDeviceUnverified):
				a.showToast(locales.NfcTapPeerUnverified(cx, string(peerUID)))
			case errors.Is(err, trust.ErrNFCKeyMismatch):
				a.showToast(locales.NfcTapKeyMismatch(cx))
			default:
				a.showErrorToast(err, locales.NfcTapVerifyFailed(cx, string(peerUID), formatMatrixError(locales.For(cx), err)))
			}
		})
	}()
}

func (a *App) nfcTapDialog(cx *core.Scope) core.Node {
	phase := core.NewSignal(cx, nfcPhaseReady)
	breatheHigh := core.NewSignal(cx, false)
	retryTick := core.NewSignal(cx, uint64(0))

	var sessionMu sync.Mutex
	var stopCurrent func()

	stopSession := func() {
		sessionMu.Lock()
		fn := stopCurrent
		stopCurrent = nil
		sessionMu.Unlock()
		if fn != nil {
			fn()
		}
	}
	cx.Cleanup(stopSession)

	startSession := func() {
		stopSession()
		phase.Set(nfcPhaseReady)

		if !a.nfcSupported(cx) {
			phase.Set(nfcPhaseUnsupported)
			return
		}
		if a.nfcSupportedOverride != nil && !nfc.Supported(cx) {
			// Running in a desktop UI test with an override: stay in Ready state.
			return
		}
		svc := a.matrix
		if svc == nil {
			return
		}

		nfc.QueryState(cx, func(info nfc.StateInfo) {
			if !a.nfcTapOpen.GetUntracked() {
				return
			}
			switch info.State {
			case nfc.StateUnsupported:
				phase.Set(nfcPhaseUnsupported)
				return
			case nfc.StateDisabled:
				phase.Set(nfcPhaseDisabled)
				return
			}

			go func() {
				localCard, err := svc.NFCLocalIdentity(context.Background())
				if err != nil {
					cx.Post(func() {
						if a.nfcTapOpen.GetUntracked() {
							a.showErrorToast(err, locales.NfcTapFailed(cx, formatMatrixError(locales.For(cx), err)))
						}
					})
					return
				}
				local := nfcverify.LocalIdentity{
					UserID:    string(localCard.UserID),
					DeviceID:  string(localCard.DeviceID),
					MasterKey: localCard.MasterKey,
					DeviceKey: localCard.DeviceKey,
					Sign:      localCard.Sign,
				}
				cx.Post(func() {
					if !a.nfcTapOpen.GetUntracked() {
						return
					}
					a.startNFCAutoAlternation(cx, local, phase, &sessionMu, &stopCurrent)
				})
			}()
		})
	}

	// Start/stop NFC hardware session when the page opens, closes, or retries.
	cx.Effect(func() {
		open := a.nfcTapOpen.Get()
		_ = retryTick.Get()
		if !open {
			stopSession()
			return
		}
		startSession()
	})

	// Gentle breathing animation for the NFC icon while waiting for a tap.
	var breatheStop func()
	stopBreathe := func() {
		if breatheStop != nil {
			breatheStop()
			breatheStop = nil
		}
	}
	cx.Cleanup(stopBreathe)
	cx.Effect(func() {
		active := a.nfcTapOpen.Get() && phase.Get() == nfcPhaseReady
		stopBreathe()
		if !active {
			breatheHigh.Set(false)
			return
		}
		breatheHigh.Set(true)
		done := make(chan struct{})
		breatheStop = func() { close(done) }
		go func() {
			t := time.NewTicker(1150 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					cx.Post(func() {
						if a.nfcTapOpen.GetUntracked() && phase.GetUntracked() == nfcPhaseReady {
							breatheHigh.Set(!breatheHigh.GetUntracked())
						}
					})
				}
			}
		}()
	})

	displayName := func() string {
		_ = a.rev.Get()
		var s string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { s = st.Account.DisplayName })
		}
		if s == "" {
			return locales.CommonUser(cx)
		}
		return s
	}
	userID := func() string {
		_ = a.rev.Get()
		var s string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { s = string(st.Account.UserID) })
		}
		return s
	}
	avatarMXC := func() id.ContentURIString {
		_ = a.rev.Get()
		var u id.ContentURIString
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { u = st.Account.AvatarMXC })
		}
		return u
	}

	closeDialog := func() {
		stopSession()
		a.nfcTapOpen.Set(false)
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.nfcTapOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.NfcTapTitle(cx) },
		Width:     uiPt(400),
		Body: []core.Node{
			core.View{
				TestID: "nfc-tap-dialog",
				Style: core.Style{
					FlexGrow:       1,
					Width:          core.Pct(100),
					MinHeight:      core.Pt(uiPt(420)),
					Padding:        edgesXY(uiPt(28), uiPt(32)),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(24),
				},
				Children: []core.Node{
					core.Dynamic(func(bodyCx *core.Scope) core.Node {
						switch phase.Get() {
						case nfcPhaseDisabled:
							return core.View{
								TestID: "nfc-tap-disabled",
								Style: core.Style{
									AlignItems: core.AlignCenter,
									Gap:        uiPt(14),
									MaxWidth:   core.Pt(uiPt(320)),
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Nfc(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: uiPt(68),
												Color:    a.roles().TextSubtle,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.NfcTapDisabledTitle(bodyCx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(18),
												FontWeight: core.FontWeightBold,
												Color:      a.roles().Text,
												TextAlign:  core.TextAlignCenter,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.NfcTapDisabledDesc(bodyCx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(13.5),
												LineHeight: uiPt(20),
												Color:      a.roles().TextSecondary,
												TextAlign:  core.TextAlignCenter,
											}
										},
									},
									core.View{
										Style: core.Style{
											Direction: core.Row,
											Gap:       uiPt(10),
											Padding:   core.Edges{Top: uiPt(6)},
										},
										Children: []core.Node{
											withTestID(a.adwCompactButton(bodyCx, func() string { return locales.NfcTapOpenSettings(bodyCx) }, adwButtonSuggested, func() {
												nfc.OpenSettings(cx, nil)
											}), "nfc-tap-open-settings"),
											withTestID(a.adwCompactButton(bodyCx, func() string { return locales.NfcTapRetry(bodyCx) }, adwButtonRegular, func() {
												retryTick.Set(retryTick.GetUntracked() + 1)
											}), "nfc-tap-retry"),
										},
									},
								},
							}

						case nfcPhaseUnsupported:
							return core.View{
								TestID: "nfc-tap-unsupported",
								Style: core.Style{
									AlignItems: core.AlignCenter,
									Gap:        uiPt(12),
									MaxWidth:   core.Pt(uiPt(320)),
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Nfc(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: uiPt(68),
												Color:    a.roles().TextSubtle,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.NfcTapUnsupportedTitle(bodyCx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(18),
												FontWeight: core.FontWeightBold,
												Color:      a.roles().Text,
												TextAlign:  core.TextAlignCenter,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.NfcTapUnsupportedDesc(bodyCx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(13.5),
												LineHeight: uiPt(20),
												Color:      a.roles().TextSecondary,
												TextAlign:  core.TextAlignCenter,
											}
										},
									},
								},
							}

						default: // nfcPhaseReady, nfcPhaseExchanging
							exchanging := phase.Get() == nfcPhaseExchanging
							return core.View{
								TestID: "nfc-tap-ready",
								Style: core.Style{
									AlignItems: core.AlignCenter,
									Gap:        uiPt(24),
									MaxWidth:   core.Pt(uiPt(320)),
								},
								Children: []core.Node{
									// Big breathing NFC icon in the near-middle.
									core.View{
										TestID: "nfc-tap-icon",
										StyleFunc: func() core.Style {
											scale := float32(0.94)
											opacity := float32(0.45)
											if exchanging || breatheHigh.Get() {
												scale = 1.06
												opacity = 1.0
											}
											return core.Style{
												Width:          core.Pt(uiPt(96)),
												Height:         core.Pt(uiPt(96)),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Opacity:        core.Alpha(opacity),
												Transform:      core.Transform{Scale: scale},
												Transition: core.Transition{
													Duration:   1150 * time.Millisecond,
													Easing:     core.EaseInOut,
													Properties: core.TransitionOpacity | core.TransitionTransform,
												},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Nfc(),
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: uiPt(84),
														Color:    a.roles().Text,
													}
												},
											},
										},
									},
									// Current account identity below the icon.
									core.View{
										TestID: "nfc-tap-identity",
										Style: core.Style{
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
										},
										Children: []core.Node{
											a.adwAvatar(
												bodyCx,
												avatarMXC,
												func() string { return state.AbbrFor(displayName()) },
												func() int { return state.ColorIndexFor(userID()) },
												uiPt(48), uiPt(999), uiPt(18),
											),
											core.Text{
												ContentFunc:   displayName,
												MaxLines:      1,
												EllipsizeMode: core.EllipsizeTail,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   uiPt(16),
														FontWeight: core.FontWeightBold,
														Color:      a.roles().Text,
														TextAlign:  core.TextAlignCenter,
													}
												},
											},
											core.Text{
												ContentFunc:   userID,
												MaxLines:      1,
												EllipsizeMode: core.EllipsizeTail,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:  uiPt(13),
														Color:     a.roles().TextSubtle,
														TextAlign: core.TextAlignCenter,
													}
												},
											},
										},
									},
									// Prompt text or exchanging indicator.
									core.Show{
										When: func() bool { return exchanging },
										Then: func(exCx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        uiPt(8),
												},
												Children: []core.Node{
													nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
													core.Text{
														ContentFunc: func() string { return locales.NfcTapExchanging(exCx) },
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize: uiPt(13.5),
																Color:    a.roles().TextSecondary,
															}
														},
													},
												},
											}
										},
										Else: func(prCx *core.Scope) core.Node {
											return core.Text{
												TestID:      "nfc-tap-prompt",
												ContentFunc: func() string { return locales.NfcTapPrompt(prCx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   uiPt(13.5),
														LineHeight: uiPt(20),
														Color:      a.roles().TextSecondary,
														TextAlign:  core.TextAlignCenter,
													}
												},
											}
										},
									},
								},
							}
						}
					}),
				},
			},
		},
	})
}

func (a *App) startNFCAutoAlternation(
	cx *core.Scope,
	local nfcverify.LocalIdentity,
	phase *core.Signal[nfcTapPhase],
	sessionMu *sync.Mutex,
	stopCurrent *func(),
) {
	ctx, cancel := context.WithCancel(context.Background())
	var (
		mu         sync.Mutex
		locked     bool
		done       bool
		readerSess *nfc.ReaderSession
		hceSess    *nfc.HostSession
	)

	cleanup := func() {
		cancel()
		mu.Lock()
		r, h := readerSess, hceSess
		readerSess, hceSess = nil, nil
		done = true
		mu.Unlock()
		if r != nil {
			r.Close()
		}
		if h != nil {
			h.Close()
		}
	}

	sessionMu.Lock()
	*stopCurrent = cleanup
	sessionMu.Unlock()

	finishOK := func(res nfcverify.ExchangeResult) {
		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		done = true
		mu.Unlock()
		cleanup()
		cx.Post(func() {
			a.handleNFCTapResult(cx, res)
		})
	}

	finishErr := func(err error) {
		mu.Lock()
		if done {
			mu.Unlock()
			return
		}
		done = true
		mu.Unlock()
		cleanup()
		cx.Post(func() {
			mobile.PlayHaptic(cx, mobile.HapticError)
			switch {
			case errors.Is(err, nfc.ErrDisabled):
				phase.Set(nfcPhaseDisabled)
			case errors.Is(err, nfc.ErrUnsupported):
				phase.Set(nfcPhaseUnsupported)
			default:
				a.showToast(locales.NfcTapFailed(cx, err.Error()))
				phase.Set(nfcPhaseReady)
			}
		})
	}

	hceHandler := nfcverify.NewHCEExchangeState(
		local,
		func() {
			mu.Lock()
			locked = true
			mu.Unlock()
			cx.Post(func() { phase.Set(nfcPhaseExchanging) })
		},
		func(err error) {
			finishErr(err)
		},
	)

	enableReader := func() {
		mu.Lock()
		if done || locked {
			mu.Unlock()
			return
		}
		oldH := hceSess
		hceSess = nil
		mu.Unlock()
		if oldH != nil {
			oldH.Close()
		}

		sess, err := nfc.StartReader(cx, nfc.ReaderOptions{
			OnTag: func(tag *nfc.IsoDepTag) {
				mu.Lock()
				if done || locked {
					mu.Unlock()
					tag.Close()
					return
				}
				locked = true
				mu.Unlock()
				phase.Set(nfcPhaseExchanging)

				go func() {
					defer tag.Close()
					opCtx, opCancel := context.WithTimeout(ctx, 5*time.Second)
					defer opCancel()
					res, err := nfcverify.RunReaderExchange(opCtx, tag, local)
					if err != nil {
						// On stray tap or brief link loss, unlock and resume alternating.
						if ctx.Err() == nil {
							mu.Lock()
							locked = false
							mu.Unlock()
							cx.Post(func() { phase.Set(nfcPhaseReady) })
							return
						}
						return
					}
					finishOK(res)
				}()
			},
			OnError: finishErr,
		})
		if err != nil {
			finishErr(err)
			return
		}
		mu.Lock()
		if done {
			mu.Unlock()
			sess.Close()
			return
		}
		readerSess = sess
		mu.Unlock()
	}

	enableHCE := func() {
		mu.Lock()
		if done || locked {
			mu.Unlock()
			return
		}
		oldR := readerSess
		readerSess = nil
		mu.Unlock()
		if oldR != nil {
			oldR.Close()
		}
		hceHandler.Reset()

		sess, err := nfc.StartHostEmulation(cx, nfc.HostOptions{
			AIDs: []string{nfcverify.CrychicAID},
			OnAPDU: func(apdu []byte, reply func([]byte)) {
				resp, completed := hceHandler.HandleAPDU(apdu)
				// Send the response APDU (e.g. 90 00) before tearing down HCE routing.
				reply(resp)
				if completed != nil {
					res := *completed
					go func() {
						// Brief grace period so Android flushes the final 90 00 RF frame.
						time.Sleep(120 * time.Millisecond)
						finishOK(res)
					}()
				}
			},
			OnDeactivated: func(_ nfc.DeactivateReason) {
				mu.Lock()
				wasLocked := locked && !done
				if wasLocked {
					locked = false
				}
				mu.Unlock()
				if wasLocked {
					hceHandler.Reset()
					phase.Set(nfcPhaseReady)
				}
			},
			OnError: finishErr,
		})
		if err != nil {
			finishErr(err)
			return
		}
		mu.Lock()
		if done {
			mu.Unlock()
			sess.Close()
			return
		}
		hceSess = sess
		mu.Unlock()
	}

	// Randomized time-sliced alternation so two phones on this screen converge
	// to complementary (Reader, HCE) roles within ~0.5s.
	go func() {
		startAsReader := rand.IntN(2) == 0
		for isReader := startAsReader; ; isReader = !isReader {
			if ctx.Err() != nil {
				return
			}
			mu.Lock()
			busy := done || locked
			mu.Unlock()
			if !busy {
				r := isReader
				cx.Post(func() {
					if r {
						enableReader()
					} else {
						enableHCE()
					}
				})
			}
			wait := time.Duration(420+rand.IntN(330)) * time.Millisecond
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
	}()
}
