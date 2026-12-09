import AppKit
import SwiftUI

final class WorkspaceDiffTextView: NSTextView {
    func configureSourceDisplay() {
        // Read-only source needs selection and copying, not prose services.
        // Completion and Writing Tools are separate from text-checking flags;
        // leaving them enabled initializes text-generation services on main.
        enabledTextCheckingTypes = 0
        isAutomaticTextCompletionEnabled = false
        if #available(macOS 15.0, *) { writingToolsBehavior = .none }
    }

    var diff = WorkspaceDiff("")
    var lineRanges: [NSRange] = []
    var onCopy: ((WorkspaceCopyFeedback) -> Void)?

    struct Anchor {
        let line: WorkspaceDiff.Line
        let index: Int
        let offset: CGFloat
    }

    func lineIndex(at character: Int) -> Int? {
        guard !lineRanges.isEmpty else { return nil }
        var low = 0, high = lineRanges.count
        while low < high {
            let middle = (low + high) / 2
            if lineRanges[middle].location <= character { low = middle + 1 } else { high = middle }
        }
        return max(0, low - 1)
    }

    func lineRect(_ index: Int) -> NSRect? {
        guard lineRanges.indices.contains(index), let layout = layoutManager, let container = textContainer else { return nil }
        let range = lineRanges[index]
        guard range.length > 0 else { return nil }
        let glyphs = layout.glyphRange(forCharacterRange: NSRange(location: range.location, length: 1), actualCharacterRange: nil)
        var rect = layout.boundingRect(forGlyphRange: glyphs, in: container)
        rect.origin.y += textContainerOrigin.y
        return rect
    }

    func readingAnchor() -> Anchor? {
        guard let scroll = enclosingScrollView, let layout = layoutManager, let container = textContainer else { return nil }
        let y = scroll.documentVisibleRect.minY
        let point = NSPoint(x: 0, y: max(0, y - textContainerOrigin.y))
        let character = layout.characterIndex(for: point, in: container, fractionOfDistanceBetweenInsertionPoints: nil)
        guard let index = lineIndex(at: character), diff.lines.indices.contains(index), let rect = lineRect(index) else { return nil }
        return Anchor(line: diff.lines[index], index: index, offset: y - rect.minY)
    }

    func position(for anchor: Anchor) -> CGFloat? {
        // Prefer the same content nearest its previous position, then a nearby source line.
        let matches = diff.lines.indices.filter { diff.lines[$0].text == anchor.line.text && diff.lines[$0].kind == anchor.line.kind }
        let index = matches.min { abs($0 - anchor.index) < abs($1 - anchor.index) }
            ?? diff.lines.indices.filter { diff.lines[$0].new != nil || diff.lines[$0].old != nil }.min {
                abs((diff.lines[$0].new ?? diff.lines[$0].old ?? 0) - (anchor.line.new ?? anchor.line.old ?? 0))
                < abs((diff.lines[$1].new ?? diff.lines[$1].old ?? 0) - (anchor.line.new ?? anchor.line.old ?? 0))
            }
        guard let index, let rect = lineRect(index), let layout = layoutManager, let container = textContainer else { return nil }
        // A wrapped source line can occupy several visual lines. When it
        // becomes shorter, an old pixel offset must not spill into the next
        // source line. Keep the offset within this source line's new extent.
        let glyphs = layout.glyphRange(forCharacterRange: lineRanges[index], actualCharacterRange: nil)
        let height = layout.boundingRect(forGlyphRange: glyphs, in: container).height
        return max(0, rect.minY + min(max(0, anchor.offset), max(0, height - 1)))
    }

    /// Keeps partial selections and Unicode intact, removing only actual diff markers.
    func sourceText(in selection: NSRange) -> String {
        let raw = string as NSString
        var result = ""
        for (index, range) in lineRanges.enumerated() {
            guard diff.lines.indices.contains(index), [.added, .removed, .context].contains(diff.lines[index].kind), range.length > 0 else { continue }
            let content = NSRange(location: range.location + 1, length: range.length - 1)
            let intersection = NSIntersectionRange(selection, content)
            if intersection.length > 0 { result += raw.substring(with: intersection) }
        }
        return result
    }

    override func copy(_ sender: Any?) { copySource(to: .general) }

    func copySource(to pasteboard: NSPasteboard) {
        let value = sourceText(in: selectedRange())
        guard !value.isEmpty else { return }
        var feedback = WorkspaceCopyFeedback()
        feedback.copy(value, to: pasteboard)
        onCopy?(feedback)
    }

    @objc func copyUnifiedDiff(_ sender: Any?) {
        let range = selectedRange()
        let value = range.length > 0 ? (string as NSString).substring(with: range) : diff.patch
        var feedback = WorkspaceCopyFeedback()
        feedback.copy(value)
        onCopy?(feedback)
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let menu = super.menu(for: event) ?? NSMenu()
        let item = NSMenuItem(title: "Copy Unified Diff", action: #selector(copyUnifiedDiff(_:)), keyEquivalent: "")
        item.target = self
        menu.addItem(item)
        return menu
    }
}

final class WorkspaceDiffContainer: NSView {
    let scroll = NSScrollView()
    let gutter = WorkspaceDiffGutter()
    var gutterWidth: CGFloat = 66
    var onReady: (() -> Void)?
    var onResize: (() -> Void)?
    private var lastWidth: CGFloat = 0
    let preparationLabel = NSTextField(labelWithString: "Restoring reading position…")
    private(set) var preparing = false
    func showPreparation(_ value: Bool) {
        preparing = value
        preparationLabel.isHidden = !value
        scroll.isHidden = value
        gutter.isHidden = value
    }
    override var isFlipped: Bool { true }
    override init(frame: NSRect) {
        super.init(frame: frame)
        gutter.scrollView = scroll
        addSubview(gutter)
        addSubview(scroll)
        preparationLabel.textColor = .secondaryLabelColor
        preparationLabel.isHidden = true
        addSubview(preparationLabel)
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
    override func layout() {
        super.layout()
        gutter.frame = NSRect(x: 0, y: 0, width: gutterWidth, height: bounds.height)
        scroll.frame = NSRect(x: gutterWidth, y: 0, width: max(0, bounds.width - gutterWidth), height: bounds.height)
        gutter.needsDisplay = true
        preparationLabel.frame = NSRect(x: 12, y: 12, width: max(0, bounds.width - 24), height: 24)
        if bounds.width != lastWidth {
            lastWidth = bounds.width
            DispatchQueue.main.async { [weak self] in self?.onResize?() }
        }
        if bounds.width > 0, bounds.height > 0, onReady != nil {
            DispatchQueue.main.async { [weak self] in
                guard let self, self.bounds.width > 0, self.bounds.height > 0,
                      let ready = self.onReady else { return }
                self.onReady = nil
                ready()
            }
        }
    }
}

final class WorkspaceDiffGutter: NSView {
    var digits = 3
    weak var scrollView: NSScrollView?
    override var isFlipped: Bool { true }
    override func draw(_ rect: NSRect) {
        guard let scroll = scrollView, let text = scroll.documentView as? WorkspaceDiffTextView,
              let layout = text.layoutManager, let container = text.textContainer else { return }
        NSColor.windowBackgroundColor.setFill()
        bounds.fill()
        let visible = scroll.documentVisibleRect
        let character = layout.characterIndex(for: NSPoint(x: 0, y: max(0, visible.minY - text.textContainerOrigin.y)),
                                                in: container, fractionOfDistanceBetweenInsertionPoints: nil)
        guard let first = text.lineIndex(at: character) else { return }
        let font = text.textStorage.flatMap { $0.length > 0 ? $0.attribute(.font, at: 0, effectiveRange: nil) as? NSFont : nil }
            ?? NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
        let attributes: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: NSColor.secondaryLabelColor]
        func number(_ n: Int?) -> String { let s = n.map(String.init) ?? ""; return String(repeating: " ", count: max(0, digits - s.count)) + s }
        for index in first..<text.diff.lines.count {
            guard let lineRect = text.lineRect(index) else { continue }
            if lineRect.minY > visible.maxY { break }
            let line = text.diff.lines[index]
            let label = "\(number(line.old)) \(number(line.new))"
            (label as NSString).draw(at: NSPoint(x: 5, y: lineRect.minY - visible.minY), withAttributes: attributes)
        }
    }
}
