// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin && !ios

package providers

import (
	"context"
	"errors"
	"runtime"
	"structs"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"

	"crychic/internal/translation"
)

const (
	appleTranslateMinMacOS          = 15
	appleUTF8Encoding               = 0x08000100
	appleSupportedPairsTimeout      = 5 * time.Second
	appleInternalErrorDomain        = "CrychicAppleTranslate"
	appleInternalUnresolvedPairCode = 1
)

type objcBlockLiteral struct {
	_               structs.HostLayout
	isa             uintptr
	flags, reserved int32
	invoke          uintptr
}

type appleRuntime struct {
	once    sync.Once
	initErr error
	osMajor int

	symCFStringCreateWithBytes uintptr
	zeroByte                   byte

	clsNSLocale       objc.Class
	clsNSDictionary   objc.Class
	clsNSError        objc.Class
	clsLTTextSession  objc.Class
	clsLTConfig       objc.Class
	clsLTTranslator   objc.Class
	clsNLRecognizer   objc.Class
	consentDelegateID objc.ID

	hasInitSourceTarget bool
	hasInitConfig       bool

	selAlloc                       objc.SEL
	selNew                         objc.SEL
	selRetain                      objc.SEL
	selRelease                     objc.SEL
	selAutorelease                 objc.SEL
	selSelf                        objc.SEL
	selUTF8String                  objc.SEL
	selRespondsToSelector          objc.SEL
	selInstancesRespondToSelector  objc.SEL
	selIsEqual                     objc.SEL
	selCount                       objc.SEL
	selObjectAtIndex               objc.SEL
	selLocaleWithIdentifier        objc.SEL
	selLocaleIdentifier            objc.SEL
	selDictionaryWithObjectForKey  objc.SEL
	selErrorWithDomainCodeUserInfo objc.SEL
	selDomain                      objc.SEL
	selCode                        objc.SEL
	selLocalizedFailureReason      objc.SEL
	selLocalizedDescription        objc.SEL
	selInitWithSourceTarget        objc.SEL
	selInitWithConfiguration       objc.SEL
	selSetSourceLocale             objc.SEL
	selSetTargetLocale             objc.SEL
	selSetDelegate                 objc.SEL
	selSetAllowOnlineTranslation   objc.SEL
	selTranslateString             objc.SEL
	selCancel                      objc.SEL
	selCancelBool                  objc.SEL
	selTargetText                  objc.SEL
	selLocalePair                  objc.SEL
	selSourceLocale                objc.SEL
	selTargetLocale                objc.SEL
	selResolvedSourceLocale        objc.SEL
	selResolvedTargetLocale        objc.SEL
	selSupportedLocalePairs        objc.SEL
	selAvailableLocalePairs        objc.SEL
	selProcessString               objc.SEL
	selDominantLanguage            objc.SEL
	selNeedsUserIntervention       objc.SEL
}

var (
	sharedAppleRuntime appleRuntime
	sharedAppleBackend = &nativeAppleBackend{rt: &sharedAppleRuntime}
)

// AppleTranslateAvailable reports whether this Mac meets the OS version
// requirement and exposes the Translation framework classes used at runtime.
func AppleTranslateAvailable() bool {
	return sharedAppleRuntime.ensureLoaded() == nil
}

// NewAppleTranslate creates a provider backed by macOS Translation.framework.
func NewAppleTranslate() translation.Provider {
	return newAppleTranslate(AppleTranslateID, sharedAppleBackend)
}

func registerPlatformProviders(registry *Registry) {
	if AppleTranslateAvailable() {
		registry.providers[AppleTranslateID] = NewAppleTranslate()
	}
}

func newConfiguredAppleTranslate(id string) (translation.Provider, error) {
	return newAppleTranslate(id, sharedAppleBackend), nil
}

func (rt *appleRuntime) ensureLoaded() error {
	rt.once.Do(func() {
		rt.initErr = rt.load()
	})
	return rt.initErr
}

func (rt *appleRuntime) load() error {
	version, _ := syscall.Sysctl("kern.osproductversion")
	rt.osMajor = parseMacOSMajor(version)
	if rt.osMajor < appleTranslateMinMacOS {
		return errors.New("Apple Translate requires macOS 15 or later")
	}

	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return err
	}
	symCF, err := purego.Dlsym(cf, "CFStringCreateWithBytes")
	if err != nil {
		return err
	}
	rt.symCFStringCreateWithBytes = symCF

	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		return err
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/Translation.framework/Translation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		return err
	}
	_, _ = purego.Dlopen("/System/Library/Frameworks/NaturalLanguage.framework/NaturalLanguage", purego.RTLD_LAZY|purego.RTLD_GLOBAL)

	rt.selAlloc = objc.RegisterName("alloc")
	rt.selNew = objc.RegisterName("new")
	rt.selRetain = objc.RegisterName("retain")
	rt.selRelease = objc.RegisterName("release")
	rt.selAutorelease = objc.RegisterName("autorelease")
	rt.selSelf = objc.RegisterName("self")
	rt.selUTF8String = objc.RegisterName("UTF8String")
	rt.selRespondsToSelector = objc.RegisterName("respondsToSelector:")
	rt.selInstancesRespondToSelector = objc.RegisterName("instancesRespondToSelector:")
	rt.selIsEqual = objc.RegisterName("isEqual:")
	rt.selCount = objc.RegisterName("count")
	rt.selObjectAtIndex = objc.RegisterName("objectAtIndex:")
	rt.selLocaleWithIdentifier = objc.RegisterName("localeWithLocaleIdentifier:")
	rt.selLocaleIdentifier = objc.RegisterName("localeIdentifier")
	rt.selDictionaryWithObjectForKey = objc.RegisterName("dictionaryWithObject:forKey:")
	rt.selErrorWithDomainCodeUserInfo = objc.RegisterName("errorWithDomain:code:userInfo:")
	rt.selDomain = objc.RegisterName("domain")
	rt.selCode = objc.RegisterName("code")
	rt.selLocalizedFailureReason = objc.RegisterName("localizedFailureReason")
	rt.selLocalizedDescription = objc.RegisterName("localizedDescription")
	rt.selInitWithSourceTarget = objc.RegisterName("initWithSourceLocale:targetLocale:")
	rt.selInitWithConfiguration = objc.RegisterName("initWithConfiguration:")
	rt.selSetSourceLocale = objc.RegisterName("setSourceLocale:")
	rt.selSetTargetLocale = objc.RegisterName("setTargetLocale:")
	rt.selSetDelegate = objc.RegisterName("setDelegate:")
	rt.selSetAllowOnlineTranslation = objc.RegisterName("setAllowOnlineTranslation:")
	rt.selTranslateString = objc.RegisterName("translateString:completionHandler:")
	rt.selCancel = objc.RegisterName("cancel")
	rt.selCancelBool = objc.RegisterName("cancel:")
	rt.selTargetText = objc.RegisterName("targetText")
	rt.selLocalePair = objc.RegisterName("localePair")
	rt.selSourceLocale = objc.RegisterName("sourceLocale")
	rt.selTargetLocale = objc.RegisterName("targetLocale")
	rt.selResolvedSourceLocale = objc.RegisterName("resolvedSourceLocale")
	rt.selResolvedTargetLocale = objc.RegisterName("resolvedTargetLocale")
	rt.selSupportedLocalePairs = objc.RegisterName("supportedLocalePairs")
	rt.selAvailableLocalePairs = objc.RegisterName("availableLocalePairsForTask:useDedicatedMachPort:completion:")
	rt.selProcessString = objc.RegisterName("processString:")
	rt.selDominantLanguage = objc.RegisterName("dominantLanguage")
	rt.selNeedsUserIntervention = objc.RegisterName("needsUserInterventionForTextSession:configuration:completion:")

	rt.clsNSLocale = objc.GetClass("NSLocale")
	rt.clsNSDictionary = objc.GetClass("NSDictionary")
	rt.clsNSError = objc.GetClass("NSError")
	rt.clsLTTextSession = objc.GetClass("_LTTextSession")
	rt.clsLTConfig = objc.GetClass("_LTTextSessionConfiguration")
	rt.clsLTTranslator = objc.GetClass("_LTTranslator")
	rt.clsNLRecognizer = objc.GetClass("NLLanguageRecognizer")

	if rt.clsNSLocale == 0 || rt.clsLTTextSession == 0 {
		return errors.New("macOS system translation is unavailable on this Mac")
	}

	sessionClassID := objc.ID(rt.clsLTTextSession)
	rt.hasInitSourceTarget = objc.Send[bool](sessionClassID, rt.selInstancesRespondToSelector, rt.selInitWithSourceTarget)
	rt.hasInitConfig = rt.clsLTConfig != 0 &&
		objc.Send[bool](sessionClassID, rt.selInstancesRespondToSelector, rt.selInitWithConfiguration) &&
		objc.Send[bool](objc.ID(rt.clsLTConfig), rt.selInstancesRespondToSelector, rt.selSetSourceLocale) &&
		objc.Send[bool](objc.ID(rt.clsLTConfig), rt.selInstancesRespondToSelector, rt.selSetTargetLocale)

	if (!rt.hasInitSourceTarget && !rt.hasInitConfig) ||
		!objc.Send[bool](sessionClassID, rt.selInstancesRespondToSelector, rt.selSetDelegate) ||
		!objc.Send[bool](sessionClassID, rt.selInstancesRespondToSelector, rt.selSetAllowOnlineTranslation) ||
		!objc.Send[bool](sessionClassID, rt.selInstancesRespondToSelector, rt.selTranslateString) {
		return errors.New("macOS system translation API is incompatible")
	}

	nsObject := objc.GetClass("NSObject")
	if nsObject == 0 {
		return errors.New("Objective-C runtime NSObject is unavailable")
	}
	consentClass, err := objc.RegisterClass(
		"CrychicAppleTranslateConsent",
		nsObject,
		nil,
		nil,
		[]objc.MethodDef{
			{
				Cmd: rt.selNeedsUserIntervention,
				Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, configuration objc.ID, completion objc.ID) {
					apple.WithAutoreleasePool(func() {
						if rt.osMajor >= 27 && !rt.hasSupportedPair(configuration) {
							errObj := rt.makeNSError(appleInternalErrorDomain, appleInternalUnresolvedPairCode, "Could not determine a supported language pair.")
							rt.callBlock(completion, 0, uintptr(errObj))
							return
						}
						rt.callBlock(completion, uintptr(configuration), 0)
					})
				},
			},
		},
	)
	if err != nil {
		return err
	}
	rt.consentDelegateID = objc.ID(consentClass).Send(rt.selNew)
	if rt.consentDelegateID == 0 {
		return errors.New("failed to instantiate Apple Translate delegate")
	}
	return nil
}

func (rt *appleRuntime) respondsTo(obj objc.ID, selector objc.SEL) bool {
	return obj != 0 && objc.Send[bool](obj, rt.selRespondsToSelector, selector)
}

func (rt *appleRuntime) nsString(s string) objc.ID {
	var ref uintptr
	if len(s) == 0 {
		ref, _, _ = purego.SyscallN(rt.symCFStringCreateWithBytes, 0, uintptr(unsafe.Pointer(&rt.zeroByte)), 0, appleUTF8Encoding, 0)
	} else {
		ref, _, _ = purego.SyscallN(rt.symCFStringCreateWithBytes, 0, uintptr(unsafe.Pointer(unsafe.StringData(s))), uintptr(len(s)), appleUTF8Encoding, 0)
		runtime.KeepAlive(s)
	}
	if ref == 0 {
		return 0
	}
	return objc.ID(ref).Send(rt.selAutorelease)
}

func (rt *appleRuntime) goString(ns objc.ID) string {
	if ns == 0 {
		return ""
	}
	ptr := objc.Send[*byte](ns, rt.selUTF8String)
	if ptr == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(ptr), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(ptr, n))
}

func (rt *appleRuntime) makeNSError(domain string, code int64, message string) objc.ID {
	if rt.clsNSError == 0 || rt.clsNSDictionary == 0 {
		return 0
	}
	userInfo := objc.ID(rt.clsNSDictionary).Send(
		rt.selDictionaryWithObjectForKey,
		rt.nsString(message),
		rt.nsString("NSLocalizedDescription"),
	)
	return objc.ID(rt.clsNSError).Send(
		rt.selErrorWithDomainCodeUserInfo,
		rt.nsString(domain),
		code,
		userInfo,
	)
}

func (rt *appleRuntime) callBlock(block objc.ID, args ...uintptr) {
	if block == 0 {
		return
	}
	lit := objc.Send[*objcBlockLiteral](block, rt.selSelf)
	if lit == nil || lit.invoke == 0 {
		return
	}
	callArgs := make([]uintptr, 0, 1+len(args))
	callArgs = append(callArgs, uintptr(block))
	callArgs = append(callArgs, args...)
	purego.SyscallN(lit.invoke, callArgs...)
}

func (rt *appleRuntime) hasSupportedPair(config objc.ID) bool {
	if !rt.respondsTo(config, rt.selResolvedSourceLocale) ||
		!rt.respondsTo(config, rt.selResolvedTargetLocale) ||
		!rt.respondsTo(config, rt.selSupportedLocalePairs) {
		return false
	}
	source := config.Send(rt.selResolvedSourceLocale)
	target := config.Send(rt.selResolvedTargetLocale)
	if source == 0 || target == 0 {
		return false
	}
	if rt.goString(source.Send(rt.selLocaleIdentifier)) == "" || rt.goString(target.Send(rt.selLocaleIdentifier)) == "" {
		return false
	}
	pairs := config.Send(rt.selSupportedLocalePairs)
	if pairs == 0 {
		return false
	}
	count := objc.Send[uint](pairs, rt.selCount)
	for i := range count {
		pair := pairs.Send(rt.selObjectAtIndex, i)
		if !rt.respondsTo(pair, rt.selSourceLocale) || !rt.respondsTo(pair, rt.selTargetLocale) {
			continue
		}
		pairSrc := pair.Send(rt.selSourceLocale)
		pairTgt := pair.Send(rt.selTargetLocale)
		if pairSrc != 0 && pairTgt != 0 &&
			objc.Send[bool](source, rt.selIsEqual, pairSrc) &&
			objc.Send[bool](target, rt.selIsEqual, pairTgt) {
			return true
		}
	}
	return false
}

type nativeAppleBackend struct {
	rt *appleRuntime
}

func (b *nativeAppleBackend) Available() error {
	return b.rt.ensureLoaded()
}

func (b *nativeAppleBackend) SupportedPairs(ctx context.Context) ([]appleLocalePair, error) {
	if err := b.rt.ensureLoaded(); err != nil {
		return nil, err
	}
	if b.rt.clsLTTranslator == 0 {
		return nil, nil
	}
	translatorID := objc.ID(b.rt.clsLTTranslator)
	if !b.rt.respondsTo(translatorID, b.rt.selAvailableLocalePairs) {
		return nil, nil
	}

	done := make(chan []appleLocalePair, 1)
	var once sync.Once
	block := apple.NewBlock(func(_ objc.Block, pairs objc.ID, _ objc.ID) {
		apple.WithAutoreleasePool(func() {
			var result []appleLocalePair
			if pairs != 0 {
				count := objc.Send[uint](pairs, b.rt.selCount)
				result = make([]appleLocalePair, 0, count)
				for i := range count {
					pair := pairs.Send(b.rt.selObjectAtIndex, i)
					if !b.rt.respondsTo(pair, b.rt.selSourceLocale) || !b.rt.respondsTo(pair, b.rt.selTargetLocale) {
						continue
					}
					src := pair.Send(b.rt.selSourceLocale)
					tgt := pair.Send(b.rt.selTargetLocale)
					if src == 0 || tgt == 0 {
						continue
					}
					srcID := b.rt.goString(src.Send(b.rt.selLocaleIdentifier))
					tgtID := b.rt.goString(tgt.Send(b.rt.selLocaleIdentifier))
					if srcID != "" && tgtID != "" {
						result = append(result, appleLocalePair{Source: srcID, Target: tgtID})
					}
				}
			}
			once.Do(func() { done <- result })
		})
	})

	apple.WithAutoreleasePool(func() {
		translatorID.Send(b.rt.selAvailableLocalePairs, int64(0), true, block)
	})
	block.Release()

	timer := time.NewTimer(appleSupportedPairsTimeout)
	defer timer.Stop()
	select {
	case pairs := <-done:
		return pairs, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, nil
	}
}

func (b *nativeAppleBackend) DetectLanguage(text string) string {
	if b.rt.ensureLoaded() != nil || b.rt.clsNLRecognizer == 0 || text == "" {
		return ""
	}
	var detected string
	apple.WithAutoreleasePool(func() {
		recognizer := objc.ID(b.rt.clsNLRecognizer).Send(b.rt.selNew)
		if recognizer == 0 {
			return
		}
		defer recognizer.Send(b.rt.selRelease)
		recognizer.Send(b.rt.selProcessString, b.rt.nsString(text))
		detected = b.rt.goString(recognizer.Send(b.rt.selDominantLanguage))
	})
	return detected
}

func (b *nativeAppleBackend) TranslateString(ctx context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error) {
	if err := b.rt.ensureLoaded(); err != nil {
		return appleTextResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return appleTextResult{}, err
	}

	type callbackOutcome struct {
		result appleTextResult
		err    error
	}

	var session objc.ID
	done := make(chan callbackOutcome, 1)
	var once sync.Once

	apple.WithAutoreleasePool(func() {
		var fromLocale objc.ID
		if sourceLocale != "" {
			fromLocale = objc.ID(b.rt.clsNSLocale).Send(b.rt.selLocaleWithIdentifier, b.rt.nsString(sourceLocale))
		}
		toLocale := objc.ID(b.rt.clsNSLocale).Send(b.rt.selLocaleWithIdentifier, b.rt.nsString(targetLocale))
		sessionClassID := objc.ID(b.rt.clsLTTextSession)
		switch {
		case b.rt.hasInitSourceTarget:
			session = sessionClassID.Send(b.rt.selAlloc).Send(b.rt.selInitWithSourceTarget, fromLocale, toLocale)
		case b.rt.hasInitConfig:
			cfg := objc.ID(b.rt.clsLTConfig).Send(b.rt.selNew)
			if cfg != 0 {
				cfg.Send(b.rt.selSetSourceLocale, fromLocale)
				cfg.Send(b.rt.selSetTargetLocale, toLocale)
				session = sessionClassID.Send(b.rt.selAlloc).Send(b.rt.selInitWithConfiguration, cfg)
				cfg.Send(b.rt.selRelease)
			}
		}
		if session == 0 {
			return
		}
		session.Send(b.rt.selSetDelegate, b.rt.consentDelegateID)
		session.Send(b.rt.selSetAllowOnlineTranslation, true)
		// Keep the session retained until both this caller and the async completion block release it.
		session.Send(b.rt.selRetain)
		block := apple.NewBlockWithCleanup(func(_ objc.Block, value objc.ID, errObj objc.ID) {
			apple.WithAutoreleasePool(func() {
				var outcome callbackOutcome
				if errObj != 0 {
					domain := b.rt.goString(errObj.Send(b.rt.selDomain))
					code := objc.Send[int64](errObj, b.rt.selCode)
					var message string
					if b.rt.respondsTo(errObj, b.rt.selLocalizedFailureReason) {
						message = b.rt.goString(errObj.Send(b.rt.selLocalizedFailureReason))
					}
					if message == "" {
						message = b.rt.goString(errObj.Send(b.rt.selLocalizedDescription))
					}
					outcome.err = classifyAppleNSError(domain, code, message, AppleTranslateID)
				} else if value != 0 {
					if b.rt.respondsTo(value, b.rt.selTargetText) {
						outcome.result.TargetText = b.rt.goString(value.Send(b.rt.selTargetText))
					}
					if b.rt.respondsTo(value, b.rt.selLocalePair) {
						if pair := value.Send(b.rt.selLocalePair); b.rt.respondsTo(pair, b.rt.selSourceLocale) {
							if src := pair.Send(b.rt.selSourceLocale); src != 0 {
								outcome.result.SourceLocale = b.rt.goString(src.Send(b.rt.selLocaleIdentifier))
							}
						}
					}
				}
				once.Do(func() { done <- outcome })
			})
		}, func() {
			apple.WithAutoreleasePool(func() {
				session.Send(b.rt.selRelease)
			})
		})
		session.Send(b.rt.selTranslateString, b.rt.nsString(text), block)
		block.Release()
	})

	if session == 0 {
		return appleTextResult{}, &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: AppleTranslateID,
			Err:        errors.New("macOS system translation session could not be created"),
		}
	}
	defer func() {
		apple.WithAutoreleasePool(func() {
			session.Send(b.rt.selRelease)
		})
	}()

	select {
	case outcome := <-done:
		return outcome.result, outcome.err
	case <-ctx.Done():
		apple.WithAutoreleasePool(func() {
			if b.rt.respondsTo(session, b.rt.selCancelBool) {
				session.Send(b.rt.selCancelBool, true)
			} else if b.rt.respondsTo(session, b.rt.selCancel) {
				session.Send(b.rt.selCancel)
			}
		})
		return appleTextResult{}, ctx.Err()
	}
}
