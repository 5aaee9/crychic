// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

import AppKit
import Foundation
import NaturalLanguage
import SwiftUI
#if canImport(Translation)
import Translation
#endif
#if canImport(_Translation_SwiftUI)
import _Translation_SwiftUI
#endif

private struct HelperRequest: Decodable, Sendable {
    let id: UInt64
    let op: String
    let source: String?
    let target: String?
    let texts: [String]?
}

private struct HelperError: Encodable, Sendable {
    let code: String
    let message: String?
}

private struct HelperResponse: Encodable, Sendable {
    let id: UInt64
    let status: String?
    let texts: [String]?
    let sourceDetected: String?
    let error: HelperError?

    enum CodingKeys: String, CodingKey {
        case id
        case status
        case texts
        case sourceDetected = "source_detected"
        case error
    }
}

private final class ResponseWriter: @unchecked Sendable {
    private let lock = NSLock()
    private let encoder = JSONEncoder()
    private let stdout = FileHandle.standardOutput

    func send(_ response: HelperResponse) {
        guard var data = try? encoder.encode(response) else { return }
        data.append(0x0A)
        lock.lock()
        defer { lock.unlock() }
        try? stdout.write(contentsOf: data)
    }

    func sendError(id: UInt64, code: String, message: String) {
        send(HelperResponse(
            id: id,
            status: nil,
            texts: nil,
            sourceDetected: nil,
            error: HelperError(code: code, message: message)
        ))
    }
}

#if canImport(Translation)

// Avoid SwiftUI macros (@State/@Binding) so swiftc works without Xcode macro plugins.
@available(macOS 15.0, *)
private struct SessionHostView: View {
    let configuration: TranslationSession.Configuration
    let onSession: (TranslationSession) async -> Void

    var body: some View {
        Color.clear
            .translationTask(configuration) { session in
                await onSession(session)
            }
    }
}

@available(macOS 15.0, *)
private struct PrepareHostView: View {
    let configuration: TranslationSession.Configuration
    let onSession: (TranslationSession) async -> Void

    var body: some View {
        VStack(spacing: 8) {
            ProgressView()
                .controlSize(.small)
        }
        .frame(width: 280, height: 96)
        .translationTask(configuration) { session in
            await onSession(session)
        }
    }
}

@available(macOS 15.0, *)
@MainActor
private final class HostedSessionState<T> {
    var session: TranslationSession?
    private var continuation: CheckedContinuation<T, Error>?
    private var resumed = false

    func attach(_ continuation: CheckedContinuation<T, Error>) {
        if resumed {
            return
        }
        self.continuation = continuation
    }

    func finish(_ result: Result<T, Error>) {
        guard !resumed else { return }
        resumed = true
        let cont = continuation
        continuation = nil
        cont?.resume(with: result)
    }
}

@available(macOS 15.0, *)
@MainActor
private final class AppleTranslatorController {
    private let writer: ResponseWriter
    private var tasks: [UInt64: Task<Void, Never>] = [:]
    private var activeWindows: [UInt64: NSWindow] = [:]
    private var visibleWindowCount = 0
    private var cachedSupportedLanguages: [Locale.Language]?

    init(writer: ResponseWriter) {
        self.writer = writer
    }

    func handle(_ request: HelperRequest) {
        if request.op == "cancel" {
            cancelTask(id: request.id)
            return
        }

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer {
                self.tasks.removeValue(forKey: request.id)
                self.closeWindow(id: request.id)
            }
            switch request.op {
            case "availability":
                await self.handleAvailability(request)
            case "translate":
                await self.handleTranslate(request)
            case "prepare":
                await self.handlePrepare(request)
            default:
                self.writer.sendError(
                    id: request.id,
                    code: "invalid_request",
                    message: "unknown operation: \(request.op)"
                )
            }
        }
        tasks[request.id] = task
    }

    func cancelAll() {
        let running = tasks
        tasks.removeAll()
        for (id, task) in running {
            task.cancel()
            closeWindow(id: id)
        }
    }

    private func cancelTask(id: UInt64) {
        if let task = tasks.removeValue(forKey: id) {
            task.cancel()
        }
        closeWindow(id: id)
    }

    private func closeWindow(id: UInt64) {
        guard let window = activeWindows.removeValue(forKey: id) else { return }
        let wasVisible = window.styleMask.contains(.titled)
        window.orderOut(nil)
        window.contentView = nil
        window.close()
        if wasVisible && visibleWindowCount > 0 {
            visibleWindowCount -= 1
            if visibleWindowCount == 0 {
                NSApp.setActivationPolicy(.prohibited)
            }
        }
    }

    private func supportedLanguages() async -> [Locale.Language] {
        if let cached = cachedSupportedLanguages, !cached.isEmpty {
            return cached
        }
        let supported = await LanguageAvailability().supportedLanguages
        if !supported.isEmpty {
            cachedSupportedLanguages = supported
        }
        return supported
    }

    private func handleAvailability(_ request: HelperRequest) async {
        guard let targetTag = request.target, !targetTag.isEmpty else {
            writer.sendError(id: request.id, code: "unsupported_language", message: "target language is required")
            return
        }
        let supported = await supportedLanguages()
        guard let target = resolveLanguage(targetTag, in: supported) else {
            writer.send(HelperResponse(id: request.id, status: "unsupported", texts: nil, sourceDetected: nil, error: nil))
            return
        }

        let availability = LanguageAvailability()
        if let sourceTag = request.source, !sourceTag.isEmpty {
            guard let source = resolveLanguage(sourceTag, in: supported) else {
                writer.send(HelperResponse(id: request.id, status: "unsupported", texts: nil, sourceDetected: nil, error: nil))
                return
            }
            if isSameLanguageBase(source, target) {
                writer.send(HelperResponse(id: request.id, status: "unsupported", texts: nil, sourceDetected: nil, error: nil))
                return
            }
            let status = await availability.status(from: source, to: target)
            writer.send(HelperResponse(id: request.id, status: statusString(status), texts: nil, sourceDetected: nil, error: nil))
            return
        }

        var anySupported = false
        for probe in orderedProbes(excluding: target, in: supported) {
            if Task.isCancelled { return }
            let status = await availability.status(from: probe, to: target)
            switch status {
            case .installed:
                writer.send(HelperResponse(id: request.id, status: "installed", texts: nil, sourceDetected: nil, error: nil))
                return
            case .supported:
                anySupported = true
            case .unsupported:
                break
            @unknown default:
                break
            }
        }
        writer.send(HelperResponse(
            id: request.id,
            status: anySupported ? "supported" : "unsupported",
            texts: nil,
            sourceDetected: nil,
            error: nil
        ))
    }

    private func handleTranslate(_ request: HelperRequest) async {
        guard let targetTag = request.target, !targetTag.isEmpty else {
            writer.sendError(id: request.id, code: "invalid_request", message: "target language is required")
            return
        }
        guard let texts = request.texts, !texts.isEmpty else {
            writer.sendError(id: request.id, code: "invalid_request", message: "at least one text segment is required")
            return
        }

        let supported = await supportedLanguages()
        guard let target = resolveLanguage(targetTag, in: supported) else {
            writer.sendError(id: request.id, code: "unsupported_language", message: "unsupported target language")
            return
        }

        let source: Locale.Language
        let explicitSource = !(request.source ?? "").isEmpty
        if let sourceTag = request.source, !sourceTag.isEmpty {
            guard let resolved = resolveLanguage(sourceTag, in: supported) else {
                writer.sendError(id: request.id, code: "unsupported_language", message: "unsupported source language")
                return
            }
            source = resolved
        } else {
            guard let detectedTag = detectSourceLanguage(texts: texts) else {
                writer.sendError(id: request.id, code: "unsupported_language", message: "could not identify source language")
                return
            }
            guard let resolved = resolveLanguage(detectedTag, in: supported) else {
                writer.sendError(id: request.id, code: "unsupported_language", message: "detected source language is unsupported")
                return
            }
            source = resolved
        }

        if isSameLanguageBase(source, target) {
            if !explicitSource && isSameLanguageVariant(source, target) {
                writer.send(HelperResponse(
                    id: request.id,
                    status: nil,
                    texts: texts,
                    sourceDetected: bcp47Identifier(source),
                    error: nil
                ))
                return
            }
            writer.sendError(id: request.id, code: "unsupported_language", message: "source and target languages must differ")
            return
        }

        let status = await LanguageAvailability().status(from: source, to: target)
        if Task.isCancelled { return }
        switch status {
        case .installed:
            break
        case .supported:
            writer.sendError(id: request.id, code: "model_required", message: "translation language model is not installed")
            return
        case .unsupported:
            writer.sendError(id: request.id, code: "unsupported_language", message: "language pair is unsupported")
            return
        @unknown default:
            writer.sendError(id: request.id, code: "unavailable", message: "translation availability is unknown")
            return
        }

        do {
            let translated: [String]
            if #available(macOS 26.0, *) {
                let session = TranslationSession(installedSource: source, target: target)
                translated = try await runBatchTranslation(session: session, texts: texts)
            } else {
                translated = try await runHostedSession(
                    id: request.id,
                    source: source,
                    target: target,
                    visible: false
                ) { session in
                    try await self.runBatchTranslation(session: session, texts: texts)
                }
            }
            if Task.isCancelled { return }
            writer.send(HelperResponse(
                id: request.id,
                status: nil,
                texts: translated,
                sourceDetected: bcp47Identifier(source),
                error: nil
            ))
        } catch is CancellationError {
            return
        } catch {
            if Task.isCancelled { return }
            let mapped = mapTranslationError(error)
            writer.sendError(id: request.id, code: mapped.code, message: mapped.message)
        }
    }

    private func handlePrepare(_ request: HelperRequest) async {
        guard let targetTag = request.target, !targetTag.isEmpty else {
            writer.sendError(id: request.id, code: "unsupported_language", message: "target language is required")
            return
        }
        let supported = await supportedLanguages()
        guard let target = resolveLanguage(targetTag, in: supported) else {
            writer.sendError(id: request.id, code: "unsupported_language", message: "unsupported target language")
            return
        }

        let source: Locale.Language
        if let sourceTag = request.source, !sourceTag.isEmpty {
            guard let resolved = resolveLanguage(sourceTag, in: supported) else {
                writer.sendError(id: request.id, code: "unsupported_language", message: "unsupported source language")
                return
            }
            if isSameLanguageBase(resolved, target) {
                writer.sendError(id: request.id, code: "unsupported_language", message: "source and target languages must differ")
                return
            }
            source = resolved
        } else {
            guard let fallback = orderedProbes(excluding: target, in: supported).first else {
                writer.sendError(id: request.id, code: "unsupported_language", message: "no compatible source language available")
                return
            }
            source = fallback
        }

        let status = await LanguageAvailability().status(from: source, to: target)
        if Task.isCancelled { return }
        switch status {
        case .installed:
            writer.send(HelperResponse(id: request.id, status: "installed", texts: nil, sourceDetected: nil, error: nil))
            return
        case .unsupported:
            writer.sendError(id: request.id, code: "unsupported_language", message: "language pair is unsupported")
            return
        case .supported:
            break
        @unknown default:
            writer.sendError(id: request.id, code: "unavailable", message: "translation availability is unknown")
            return
        }

        do {
            try await runHostedSession(
                id: request.id,
                source: source,
                target: target,
                visible: true
            ) { session in
                try await session.prepareTranslation()
            }
            if Task.isCancelled { return }
            let postStatus = await LanguageAvailability().status(from: source, to: target)
            if postStatus == .installed {
                writer.send(HelperResponse(id: request.id, status: "installed", texts: nil, sourceDetected: nil, error: nil))
            } else {
                writer.sendError(id: request.id, code: "model_required", message: "language model installation did not complete")
            }
        } catch is CancellationError {
            return
        } catch {
            if Task.isCancelled { return }
            let mapped = mapTranslationError(error)
            writer.sendError(id: request.id, code: mapped.code, message: mapped.message)
        }
    }

    private func runBatchTranslation(session: TranslationSession, texts: [String]) async throws -> [String] {
        let requests = texts.enumerated().map { index, text in
            TranslationSession.Request(sourceText: text, clientIdentifier: String(index))
        }
        return try await withTaskCancellationHandler {
            let responses = try await session.translations(from: requests)
            var ordered = Array(repeating: "", count: texts.count)
            var filled = Array(repeating: false, count: texts.count)
            for (fallbackIndex, response) in responses.enumerated() {
                if let cid = response.clientIdentifier, let idx = Int(cid), idx >= 0, idx < texts.count {
                    ordered[idx] = response.targetText
                    filled[idx] = true
                } else if fallbackIndex < texts.count && !filled[fallbackIndex] {
                    ordered[fallbackIndex] = response.targetText
                    filled[fallbackIndex] = true
                }
            }
            if filled.contains(false) {
                throw NSError(
                    domain: "CrychicAppleTranslate",
                    code: 1,
                    userInfo: [NSLocalizedDescriptionKey: "incomplete translation batch response"]
                )
            }
            return ordered
        } onCancel: {
            if #available(macOS 26.0, *) {
                session.cancel()
            }
        }
    }

    private func runHostedSession<T>(
        id: UInt64,
        source: Locale.Language,
        target: Locale.Language,
        visible: Bool,
        work: @escaping (TranslationSession) async throws -> T
    ) async throws -> T {
        let configuration = TranslationSession.Configuration(source: source, target: target)
        let state = HostedSessionState<T>()

        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<T, Error>) in
                state.attach(continuation)
                if Task.isCancelled {
                    state.finish(.failure(CancellationError()))
                    return
                }

                let onSession: (TranslationSession) async -> Void = { session in
                    state.session = session
                    if Task.isCancelled {
                        if #available(macOS 26.0, *) {
                            session.cancel()
                        }
                        self.closeWindow(id: id)
                        state.finish(.failure(CancellationError()))
                        return
                    }
                    do {
                        let value = try await work(session)
                        self.closeWindow(id: id)
                        state.finish(.success(value))
                    } catch {
                        self.closeWindow(id: id)
                        state.finish(.failure(error))
                    }
                }

                let window: NSWindow
                if visible {
                    if self.visibleWindowCount == 0 {
                        NSApp.setActivationPolicy(.accessory)
                    }
                    self.visibleWindowCount += 1
                    let size = CGSize(width: 280, height: 96)
                    let screen = NSScreen.main?.visibleFrame ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
                    let origin = CGPoint(x: screen.midX - size.width / 2, y: screen.midY - size.height / 2)
                    window = NSWindow(
                        contentRect: NSRect(origin: origin, size: size),
                        styleMask: [.titled],
                        backing: .buffered,
                        defer: false
                    )
                    window.title = "Crychic"
                    window.isReleasedWhenClosed = false
                    window.contentView = NSHostingView(rootView: PrepareHostView(configuration: configuration, onSession: onSession))
                    window.orderFrontRegardless()
                    NSApp.activate(ignoringOtherApps: true)
                } else {
                    window = NSWindow(
                        contentRect: NSRect(x: -20000, y: -20000, width: 1, height: 1),
                        styleMask: [.borderless],
                        backing: .buffered,
                        defer: false
                    )
                    window.isReleasedWhenClosed = false
                    window.isOpaque = false
                    window.alphaValue = 0
                    window.ignoresMouseEvents = true
                    window.sharingType = .none
                    window.contentView = NSHostingView(rootView: SessionHostView(configuration: configuration, onSession: onSession))
                    window.orderBack(nil)
                }
                self.activeWindows[id] = window
            }
        } onCancel: {
            Task { @MainActor [weak self] in
                if #available(macOS 26.0, *) {
                    state.session?.cancel()
                }
                self?.closeWindow(id: id)
                state.finish(.failure(CancellationError()))
            }
        }
    }

    private func detectSourceLanguage(texts: [String]) -> String? {
        var sample = ""
        for text in texts {
            let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty { continue }
            if !sample.isEmpty {
                sample.append("\n")
            }
            sample.append(trimmed)
            if sample.count >= 2000 {
                break
            }
        }
        guard !sample.isEmpty else { return nil }
        let recognizer = NLLanguageRecognizer()
        recognizer.processString(sample)
        guard let dominant = recognizer.dominantLanguage, dominant != .undetermined else {
            return nil
        }
        return dominant.rawValue
    }

    private func resolveLanguage(_ identifier: String, in supported: [Locale.Language]) -> Locale.Language? {
        let requested = Locale.Language(identifier: identifier)
        let reqCode = requested.languageCode?.identifier.lowercased() ?? ""
        guard !reqCode.isEmpty else { return nil }

        if reqCode == "zh" {
            let wantTraditional = isTraditionalChinese(requested)
            return supported.first { candidate in
                guard candidate.languageCode?.identifier.lowercased() == "zh" else { return false }
                return isTraditionalChinese(candidate) == wantTraditional
            }
        }

        if let reqRegion = requested.region?.identifier.lowercased(), !reqRegion.isEmpty {
            if let exact = supported.first(where: {
                $0.languageCode?.identifier.lowercased() == reqCode &&
                    $0.region?.identifier.lowercased() == reqRegion
            }) {
                return exact
            }
        }

        if let equivalent = supported.first(where: { $0.isEquivalent(to: requested) }) {
            return equivalent
        }

        if reqCode == "en" {
            if let us = supported.first(where: {
                $0.languageCode?.identifier.lowercased() == "en" &&
                    $0.region?.identifier.lowercased() == "us"
            }) {
                return us
            }
        }

        return supported.first(where: { $0.languageCode?.identifier.lowercased() == reqCode })
    }

    private func orderedProbes(excluding target: Locale.Language, in supported: [Locale.Language]) -> [Locale.Language] {
        let filtered = supported.filter { !isSameLanguageBase($0, target) }
        return filtered.sorted { lhs, rhs in
            probePriority(lhs) < probePriority(rhs)
        }
    }

    private func probePriority(_ lang: Locale.Language) -> Int {
        switch lang.languageCode?.identifier.lowercased() {
        case "en":
            return lang.region?.identifier.lowercased() == "us" ? 0 : 1
        case "zh":
            return 2
        case "es":
            return 3
        default:
            return 10
        }
    }

    private func isTraditionalChinese(_ lang: Locale.Language) -> Bool {
        if let script = lang.script?.identifier.lowercased() {
            return script == "hant"
        }
        if let region = lang.region?.identifier.lowercased() {
            return region == "tw" || region == "hk" || region == "mo"
        }
        return false
    }

    private func isSameLanguageBase(_ lhs: Locale.Language, _ rhs: Locale.Language) -> Bool {
        guard let l = lhs.languageCode?.identifier.lowercased(),
              let r = rhs.languageCode?.identifier.lowercased()
        else {
            return false
        }
        return l == r
    }

    private func isSameLanguageVariant(_ lhs: Locale.Language, _ rhs: Locale.Language) -> Bool {
        guard isSameLanguageBase(lhs, rhs) else { return false }
        if lhs.languageCode?.identifier.lowercased() == "zh" {
            return isTraditionalChinese(lhs) == isTraditionalChinese(rhs)
        }
        return true
    }

    private func bcp47Identifier(_ lang: Locale.Language) -> String {
        if lang.languageCode?.identifier.lowercased() == "zh" {
            return isTraditionalChinese(lang) ? "zh-Hant" : "zh-Hans"
        }
        return lang.minimalIdentifier.replacingOccurrences(of: "_", with: "-")
    }

    private func statusString(_ status: LanguageAvailability.Status) -> String {
        switch status {
        case .installed:
            return "installed"
        case .supported:
            return "supported"
        case .unsupported:
            return "unsupported"
        @unknown default:
            return "unavailable"
        }
    }

    private func mapTranslationError(_ error: Error) -> (code: String, message: String) {
        if #available(macOS 26.0, *), TranslationError.notInstalled ~= error {
            return ("model_required", error.localizedDescription)
        }
        if TranslationError.unsupportedLanguagePairing ~= error ||
            TranslationError.unsupportedSourceLanguage ~= error ||
            TranslationError.unsupportedTargetLanguage ~= error ||
            TranslationError.unableToIdentifyLanguage ~= error {
            return ("unsupported_language", error.localizedDescription)
        }
        if TranslationError.nothingToTranslate ~= error {
            return ("invalid_request", error.localizedDescription)
        }
        if #available(macOS 26.0, *), TranslationError.alreadyCancelled ~= error {
            return ("temporary", error.localizedDescription)
        }
        let nsError = error as NSError
        if nsError.domain == NSCocoaErrorDomain && nsError.code == NSUserCancelledError {
            return ("user_cancelled", error.localizedDescription)
        }
        let lowered = error.localizedDescription.lowercased()
        if lowered.contains("cancel") {
            return ("user_cancelled", error.localizedDescription)
        }
        if lowered.contains("download") || lowered.contains("install") {
            return ("model_required", error.localizedDescription)
        }
        return ("failed", error.localizedDescription)
    }
}

#endif

@MainActor
private final class AppDelegate: NSObject, NSApplicationDelegate {
    private let writer = ResponseWriter()
    private var controller: AnyObject?

    func applicationDidFinishLaunching(_ notification: Notification) {
        #if canImport(Translation)
        if #available(macOS 15.0, *) {
            controller = AppleTranslatorController(writer: writer)
        }
        #endif
        startStdinLoop()
    }

    private func dispatchRequest(_ request: HelperRequest) {
        #if canImport(Translation)
        if #available(macOS 15.0, *), let ctrl = controller as? AppleTranslatorController {
            ctrl.handle(request)
            return
        }
        #endif
        writer.sendError(
            id: request.id,
            code: "unavailable",
            message: "Apple Translate requires macOS 15 or later"
        )
    }

    private func shutdown() {
        #if canImport(Translation)
        if #available(macOS 15.0, *), let ctrl = controller as? AppleTranslatorController {
            ctrl.cancelAll()
        }
        #endif
        NSApp.terminate(nil)
    }

    private func startStdinLoop() {
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let decoder = JSONDecoder()
            var buffer = Data()
            let stdin = FileHandle.standardInput

            while true {
                let chunk = stdin.availableData
                if chunk.isEmpty {
                    break
                }
                buffer.append(chunk)
                while let newlineIndex = buffer.firstIndex(of: 0x0A) {
                    let line = buffer.subdata(in: buffer.startIndex..<newlineIndex)
                    buffer.removeSubrange(buffer.startIndex...newlineIndex)
                    guard !line.isEmpty else { continue }
                    guard let request = try? decoder.decode(HelperRequest.self, from: line) else {
                        continue
                    }
                    Task { @MainActor [weak self] in
                        self?.dispatchRequest(request)
                    }
                }
            }

            Task { @MainActor [weak self] in
                self?.shutdown()
            }
        }
    }
}

signal(SIGPIPE, SIG_IGN)
MainActor.assumeIsolated {
    let app = NSApplication.shared
    app.setActivationPolicy(.prohibited)
    let delegate = AppDelegate()
    app.delegate = delegate
    withExtendedLifetime(delegate) {
        app.run()
    }
}
