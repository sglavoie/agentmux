import AppKit
import SwiftUI

/// TextKit keeps large patches selectable; the ruler is decoration, never clipboard text.
struct WorkspaceDiffView: NSViewRepresentable {
    let diff: WorkspaceDiff
    let identity: String
    let loading: Bool
    let jump: Int?
    let jumpSequence: Int
    var reviewState: WorkspaceReviewState? = nil
    var fontSize: CGFloat = 12
    var wrapLines = false
    var compactMetadata = true
    var focusRequest: UUID?
    var onVisibleHunk: ((Int?) -> Void)?
    var onCopy: ((WorkspaceCopyFeedback) -> Void)?

    func makeCoordinator() -> Coordinator { Coordinator() }
    func makeNSView(context: Context) -> WorkspaceDiffContainer {
        let container = WorkspaceDiffContainer()
        let scroll = container.scroll
        scroll.hasVerticalScroller = true
        scroll.hasHorizontalScroller = true
        scroll.borderType = .noBorder
        scroll.automaticallyAdjustsContentInsets = false
        scroll.contentInsets = NSEdgeInsetsZero
        let text = WorkspaceDiffTextView(frame: scroll.contentView.bounds)
        text.configureSourceDisplay()
        text.isEditable = false
        text.isSelectable = true
        text.isRichText = true
        text.isVerticallyResizable = true
        text.autoresizingMask = [.width]
        text.minSize = .zero
        text.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        text.textContainerInset = NSSize(width: 8, height: 10)
        text.setAccessibilityLabel("Unified diff; copy selects source text without line numbers or diff markers")
        scroll.documentView = text
        context.coordinator.gutter = container.gutter
        context.coordinator.observe(scroll, store: reviewState)
        return container
    }

    static func dismantleNSView(_ container: WorkspaceDiffContainer, coordinator: Coordinator) {
        coordinator.cancelPreparation()
        coordinator.updating = true
        container.onResize = nil
        container.onReady = nil
    }

    func updateNSView(_ container: WorkspaceDiffContainer, context: Context) {
        update(container, state: context.coordinator)
    }

    private func update(_ container: WorkspaceDiffContainer, state: Coordinator) {
        guard container.bounds.width > 0, container.bounds.height > 0 else {
            container.onReady = { [weak container, weak state] in
                guard let container, let state else { return }
                update(container, state: state)
            }
            return
        }
        container.onReady = nil
        container.onResize = { [weak container, weak state] in
            guard let container, let state else { return }
            update(container, state: state)
        }
        let scroll = container.scroll
        guard var text = scroll.documentView as? WorkspaceDiffTextView else { return }
        text.onCopy = onCopy
        state.onVisibleHunk = onVisibleHunk
        guard !loading else {
            state.cancelPreparation()
            container.showPreparation(false)
            return
        }
        let contentChanged = state.identity != identity || state.diff != diff || state.fontSize != fontSize || state.compactMetadata != compactMetadata
        let resized = wrapLines && state.layoutWidth != container.bounds.width
        let request = Coordinator.LayoutRequest(identity: identity, diff: diff, font: fontSize,
            wrap: wrapLines, compact: compactMetadata, width: container.bounds.width)
        if state.preparing != nil && state.preparing != request {
            state.cancelPreparation()
            container.showPreparation(false)
        }
        if contentChanged || state.wrapLines != wrapLines || resized {
            // Capture the actual displayed document, never a pending replacement.
            if let previous = state.identity {
                state.positions[previous] = scroll.contentView.bounds.origin
                state.anchors[previous] = text.readingAnchor()
            }
            let position = state.preparedRequest == request ? state.preparedPosition : state.positions[identity] ?? reviewState?.position(identity) ?? .zero
            let anchor = state.preparedRequest == request ? state.preparedAnchor : state.anchors[identity]
            let initialViewportOnly = diff.lines.count > 1000 && anchor == nil && position == .zero
            if diff.lines.count > 1000 && !initialViewportOnly && state.preparedRequest != request {
                container.showPreparation(true)
                guard state.preparing != request else { return }
                state.preparing = request
                state.preparedPosition = position
                state.preparedAnchor = anchor
                let rendered = state.render(diff, fontSize: fontSize, compactMetadata: compactMetadata)
                let digits = max(3, String(diff.lines.compactMap { max($0.old ?? 0, $0.new ?? 0) }.max() ?? 0).count)
                let gutter = CGFloat(digits * 2 + 3) * fontSize * 0.61
                let width = wrapLines ? max(1, container.bounds.width - gutter - text.textContainerInset.width * 2) : CGFloat.greatestFiniteMagnitude
                let ticket = UUID()
                state.preparationID = ticket
                let work = DispatchWorkItem { [weak state, weak container] in
                    let prepared = WorkspacePreparedDiff(text: rendered.text, width: width)
                    DispatchQueue.main.async {
                        guard let state, let container, state.preparing == request, state.preparationID == ticket else { return }
                        state.prepared = prepared
                        state.preparedRequest = request
                        state.preparing = nil
                        state.preparation = nil
                        container.onResize?()
                    }
                }
                state.preparation = work
                Coordinator.layoutQueue.async(execute: work)
                return
            }
            state.updating = true
            defer { state.updating = false }
            container.showPreparation(false)
            let retainedSelection = state.identity == identity && state.diff == diff && state.compactMetadata == compactMetadata
                ? text.selectedRanges : nil
            state.layoutWidth = container.bounds.width
            state.identity = identity
            state.diff = diff
            state.fontSize = fontSize
            state.wrapLines = wrapLines
            state.compactMetadata = compactMetadata
            state.hasReportedHunk = false
            let prepared = state.preparedRequest == request ? state.prepared : nil
            let digits = max(3, String(diff.lines.compactMap { max($0.old ?? 0, $0.new ?? 0) }.max() ?? 0).count)
            container.gutter.digits = digits
            container.gutterWidth = CGFloat(digits * 2 + 3) * fontSize * 0.61
            container.needsLayout = true
            container.layoutSubtreeIfNeeded()
            scroll.hasHorizontalScroller = !wrapLines
            if let prepared {
                let hadFocus = text.window?.firstResponder === text
                let replacement = WorkspaceDiffTextView(frame: NSRect(x: 0, y: 0, width: scroll.contentSize.width,
                    height: max(scroll.contentSize.height, prepared.height + 20)), textContainer: prepared.container)
                replacement.configureSourceDisplay()
                replacement.isEditable = false
                replacement.isSelectable = true
                replacement.isRichText = true
                replacement.isVerticallyResizable = true
                replacement.isHorizontallyResizable = !wrapLines
                replacement.autoresizingMask = [.width]
                replacement.minSize = .zero
                replacement.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
                replacement.textContainerInset = NSSize(width: 8, height: 10)
                // Geometry was already computed off-main. Tracking the view
                // would invalidate it on attachment; onResize prepares a fresh
                // graph when the viewport width changes instead.
                prepared.container.widthTracksTextView = false
                replacement.setAccessibilityLabel("Unified diff; copy selects source text without line numbers or diff markers")
                replacement.onCopy = onCopy
                if let retainedSelection { replacement.selectedRanges = retainedSelection }
                scroll.documentView = replacement
                text = replacement
                state.displayedLayout = prepared
                if hadFocus { text.window?.makeFirstResponder(text) }
            } else {
                text.layoutManager?.allowsNonContiguousLayout = initialViewportOnly
                text.isHorizontallyResizable = !wrapLines
                text.textContainer?.widthTracksTextView = wrapLines
                text.textContainer?.containerSize = NSSize(width: wrapLines ? scroll.contentSize.width : CGFloat.greatestFiniteMagnitude,
                                                           height: CGFloat.greatestFiniteMagnitude)
                if wrapLines { text.setFrameSize(NSSize(width: scroll.contentSize.width, height: text.frame.height)) }
            }
            scroll.tile()
            if contentChanged || prepared != nil {
                let rendered = state.render(diff, fontSize: fontSize, compactMetadata: compactMetadata)
                state.hunkRanges = rendered.hunks
                text.diff = diff
                text.lineRanges = rendered.lines
                if prepared == nil { text.textStorage?.setAttributedString(rendered.text) }
            }
            state.prepared = nil
            state.preparedRequest = nil
            // New large files only need the first viewport. Restoring a reading
            // position needs final geometry: TextKit's estimated document size
            // otherwise clamps or shifts the saved point during layout.
            if let tc = text.textContainer {
                if initialViewportOnly {
                    text.layoutManager?.ensureLayout(forBoundingRect: scroll.documentVisibleRect, in: tc)
                } else if let layout = text.layoutManager {
                    if prepared == nil {
                        layout.ensureLayout(forCharacterRange: NSRange(location: 0, length: text.textStorage?.length ?? 0))
                    }
                    // NSTextView can still have its pre-wrap height here.
                    // Resize before scrolling so NSClipView does not clamp a
                    // deep saved position to that obsolete document boundary.
                    let height = max(scroll.contentSize.height, layout.usedRect(for: tc).maxY + text.textContainerInset.height * 2)
                    text.setFrameSize(NSSize(width: text.frame.width, height: height))
                }
            }
            var restored = position
            if let anchor, let y = text.position(for: anchor) { restored.y = y }
            if wrapLines { restored.x = 0 }
            scroll.contentView.scroll(to: restored)
            scroll.reflectScrolledClipView(scroll.contentView)
            state.positions[identity] = scroll.contentView.bounds.origin
            reviewState?.savePosition(scroll.contentView.bounds.origin, id: identity)
            state.gutter?.needsDisplay = true
        }
        if state.jumpSequence != jumpSequence {
            state.jumpSequence = jumpSequence
            if let jump, state.hunkRanges.indices.contains(jump) {
                let range = state.hunkRanges[jump]
                text.scrollRangeToVisible(range)
                text.showFindIndicator(for: range)
            }
        }
        state.reportVisibleHunk(scroll)
        if state.focusRequest != focusRequest {
            state.focusRequest = focusRequest
            if let focusRequest {
                DispatchQueue.main.async { [weak container, weak text, weak state] in
                    guard let container, let text, state?.focusRequest == focusRequest else { return }
                    container.window?.makeFirstResponder(text)
                }
            }
        }
    }

    static func render(_ diff: WorkspaceDiff, fontSize: CGFloat = 12, compactMetadata: Bool = false) -> (text: NSAttributedString, hunks: [NSRange], lines: [NSRange]) {
        let result = NSMutableAttributedString()
        result.beginEditing()
        defer { result.endEditing() }
        let font = NSFont.monospacedSystemFont(ofSize: fontSize, weight: .regular)
        let headingFont = NSFont.monospacedSystemFont(ofSize: fontSize, weight: .semibold)
        let added = NSColor.systemGreen.withAlphaComponent(0.14)
        let removed = NSColor.systemRed.withAlphaComponent(0.14)
        let heading = NSColor.controlAccentColor.withAlphaComponent(0.14)
        let addedWord = NSColor.systemGreen.withAlphaComponent(0.34)
        let removedWord = NSColor.systemRed.withAlphaComponent(0.34)
        var hunks: [NSRange] = [], ranges: [NSRange] = []
        for (index, line) in diff.lines.enumerated() {
            if compactMetadata && diff.redundantHeader(index) {
                ranges.append(NSRange(location: result.length, length: 0))
                continue
            }
            var attributes: [NSAttributedString.Key: Any] = [
                .font: font,
                .foregroundColor: NSColor.labelColor
            ]
            switch line.kind {
            case .added: attributes[.backgroundColor] = added
            case .removed: attributes[.backgroundColor] = removed
            case .hunk:
                attributes[.backgroundColor] = heading
                attributes[.font] = headingFont
                hunks.append(NSRange(location: result.length, length: line.text.utf16.count))
            case .metadata: attributes[.foregroundColor] = NSColor.secondaryLabelColor
            case .context: break
            }
            let row = line.text + (index + 1 < diff.lines.count ? "\n" : "")
            ranges.append(NSRange(location: result.length, length: row.utf16.count))
            let styled = NSMutableAttributedString(string: row, attributes: attributes)
            for range in diff.changedWords[index] ?? [] {
                styled.addAttribute(.backgroundColor, value: line.kind == .added ? addedWord : removedWord, range: range)
            }
            result.append(styled)
        }
        return (result, hunks, ranges)
    }

    final class Coordinator {
        private struct RenderKey: Equatable {
            let diff: WorkspaceDiff
            let fontSize: CGFloat
            let compactMetadata: Bool
        }
        private var renderKey: RenderKey?
        private var rendered: (text: NSAttributedString, hunks: [NSRange], lines: [NSRange])?

        // Width, wrapping and file identity change layout, not attributed text.
        // Keep only the current content's render, including its source ranges,
        // so preparing and attaching a new TextKit graph do not render it twice.
        func render(_ diff: WorkspaceDiff, fontSize: CGFloat, compactMetadata: Bool)
            -> (text: NSAttributedString, hunks: [NSRange], lines: [NSRange]) {
            let key = RenderKey(diff: diff, fontSize: fontSize, compactMetadata: compactMetadata)
            if renderKey == key, let rendered { return rendered }
            let result = WorkspaceDiffView.render(diff, fontSize: fontSize, compactMetadata: compactMetadata)
            renderKey = key
            rendered = result
            return result
        }

        var focusRequest: UUID?
        weak var gutter: WorkspaceDiffGutter?
        private var observer: NSObjectProtocol?
        private var store: WorkspaceReviewState?
        var onVisibleHunk: ((Int?) -> Void)?
        private var reportedHunk: Int?
        var hasReportedHunk = false
        func reportVisibleHunk(_ scroll: NSScrollView) {
            guard let text = scroll.documentView as? WorkspaceDiffTextView else { return }
            let line = text.readingAnchor()?.index ?? 0
            var hunk = text.diff.hunks.isEmpty ? nil : (text.diff.hunks.lastIndex { $0 <= line } ?? 0)
            // A jump near the end cannot put its heading at the top. Prefer the
            // heading actually visible in the viewport over preceding context.
            if let upcoming = text.diff.hunks.firstIndex(where: { $0 >= line }),
               let rect = text.lineRect(text.diff.hunks[upcoming]), rect.intersects(scroll.documentVisibleRect) {
                hunk = upcoming
            }
            guard !hasReportedHunk || reportedHunk != hunk else { return }
            hasReportedHunk = true
            reportedHunk = hunk
            let currentIdentity = identity
            DispatchQueue.main.async { [weak self] in
                guard let self, self.identity == currentIdentity, self.reportedHunk == hunk else { return }
                self.onVisibleHunk?(hunk)
            }
        }
        func observe(_ scroll: NSScrollView, store: WorkspaceReviewState?) {
            self.store = store
            scroll.contentView.postsBoundsChangedNotifications = true
            observer = NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification,
                object: scroll.contentView, queue: .main) { [weak self, weak scroll] _ in
                guard let self, !self.updating, self.preparing == nil, let scroll, scroll.window != nil, let id = self.identity else { return }
                let point = scroll.contentView.bounds.origin
                self.positions[id] = point
                self.store?.savePosition(point, id: id)
                self.gutter?.needsDisplay = true
                self.reportVisibleHunk(scroll)
            }
        }
        deinit { if let observer { NotificationCenter.default.removeObserver(observer) } }
        struct LayoutRequest: Equatable {
            let identity: String
            let diff: WorkspaceDiff
            let font: CGFloat
            let wrap: Bool
            let compact: Bool
            let width: CGFloat
        }
        static let layoutQueue = DispatchQueue(label: "io.github.sglavoie.agentmux.diff-layout", qos: .userInitiated)
        var preparing: LayoutRequest?
        var preparedRequest: LayoutRequest?
        var preparation: DispatchWorkItem?
        var preparationID = UUID()
        var prepared: WorkspacePreparedDiff?
        var preparedPosition = NSPoint.zero
        var preparedAnchor: WorkspaceDiffTextView.Anchor?
        // NSTextStorage must outlive the layout manager installed in the view.
        var displayedLayout: WorkspacePreparedDiff?
        var layoutWidth: CGFloat = 0
        func cancelPreparation() {
            preparationID = UUID()
            preparation?.cancel()
            preparation = nil; preparing = nil; prepared = nil; preparedRequest = nil
        }
        var updating = false
        var identity: String?
        var diff: WorkspaceDiff?
        var positions: [String: NSPoint] = [:]
        // Content anchors are memory-only; preferences never persist source text.
        var anchors: [String: WorkspaceDiffTextView.Anchor] = [:]
        var hunkRanges: [NSRange] = []
        var jumpSequence = 0
        var fontSize: CGFloat = 0
        var wrapLines = false
        var compactMetadata = true
    }
}
