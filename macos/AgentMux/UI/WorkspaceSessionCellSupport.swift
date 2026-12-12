import AppKit

/// Projects keep their palette slot while live, even when sidebar filters hide them.
struct WorkspaceProjectTitleColors: Equatable {
    private var slots: [String: Int] = [:]

    mutating func update(projects: Set<String>) {
        slots = slots.filter { projects.contains($0.key) }
        let newProjects = projects.subtracting(slots.keys)
        guard !newProjects.isEmpty else { return }
        let count = Self.palette.count
        var uses = Array(repeating: 0, count: count)
        for slot in slots.values { uses[slot] += 1 }
        for project in newProjects.sorted() {
            // A stable hash gives each project a preferred hue. Prefer unused
            // hues, then spread repeats evenly if the sidebar exceeds the palette.
            let hash = project.precomposedStringWithCanonicalMapping.utf8.reduce(UInt64(0xcbf29ce484222325)) { hash, byte in
                (hash ^ UInt64(byte)) &* 0x100000001b3
            }
            let preferred = Int(hash % UInt64(count))
            let slot = (0..<count).map { (preferred + $0) % count }.min { uses[$0] < uses[$1] } ?? preferred
            slots[project] = slot
            uses[slot] += 1
        }
    }

    func background(for project: String?) -> NSColor? {
        project.flatMap { slots[$0] }.map { Self.palette[$0] }
    }

    static let foreground = NSColor(name: nil) { appearance in
        appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? .white : .black
    }

    private static let palette: [NSColor] = [
        (0xf5c9cd, 0x592a32), (0xf8d2ad, 0x58371e), (0xf4e19f, 0x514515),
        (0xdbe9a9, 0x3b491d), (0xc0e9b8, 0x234b28), (0xafe6d2, 0x17483e),
        (0xb6e7ed, 0x1d4651), (0xc2dcf9, 0x263e5d), (0xd3d4fa, 0x363662),
        (0xe4cff6, 0x48335d), (0xf3ccee, 0x552d52), (0xf1ccdb, 0x592c43),
    ].map { (light: UInt32, dark: UInt32) in
        NSColor(name: nil) { appearance in
            let rgb = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
            return NSColor(srgbRed: CGFloat((rgb >> 16) & 0xff) / 255,
                           green: CGFloat((rgb >> 8) & 0xff) / 255,
                           blue: CGFloat(rgb & 0xff) / 255, alpha: 1)
        }
    }
}

/// A terminal tab in a compact session row, with its own close button and
/// right-click menu so both actions address the terminal rather than its session.
@MainActor
final class WorkspaceCompactTerminalButton: NSView {
    let terminalID: String
    let closeButton = NSButton(title: "", target: nil, action: nil)
    private let titleLabel = NSTextField(labelWithString: "")
    private let detailLabel = NSTextField(labelWithString: "")
    private var titleCenterY: NSLayoutConstraint!
    private var titleTop: NSLayoutConstraint!
    private var fullTitle = ""
    var title: String {
        get { fullTitle }
        set { fullTitle = newValue; needsLayout = true }
    }
    var shortTitle = "" { didSet { needsLayout = true } }
    var detail = "" {
        didSet {
            detailLabel.stringValue = detail
            detailLabel.isHidden = detail.isEmpty
            if detail.isEmpty {
                titleTop.isActive = false
                titleCenterY.isActive = true
            } else {
                titleCenterY.isActive = false
                titleTop.isActive = true
            }
        }
    }
    var displayedTitle: String { titleLabel.stringValue }
    var displayedDetail: String { detailLabel.stringValue }
    var onSelect: (() -> Void)?
    var onClose: (() -> Void)?
    var onMenu: (() -> NSMenu?)?
    weak var dragSource: NSDraggingSource?
    private var mouseDownPoint: NSPoint?
    var isCurrent = false {
        didSet { needsDisplay = true }
    }

    init(terminalID: String) {
        self.terminalID = terminalID
        super.init(frame: .zero)
        wantsLayer = true
        layer?.cornerRadius = 5
        layer?.cornerCurve = .continuous
        setAccessibilityRole(.button)
        titleLabel.font = .systemFont(ofSize: 11, weight: .semibold)
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        titleLabel.setAccessibilityElement(false)
        titleLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(titleLabel)
        detailLabel.font = .systemFont(ofSize: 10)
        detailLabel.textColor = .secondaryLabelColor
        detailLabel.lineBreakMode = .byTruncatingTail
        detailLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        detailLabel.setAccessibilityElement(false)
        detailLabel.isHidden = true
        detailLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(detailLabel)
        closeButton.image = NSImage(systemSymbolName: "xmark", accessibilityDescription: "Close Terminal")?
            .withSymbolConfiguration(NSImage.SymbolConfiguration(pointSize: 8, weight: .bold))
        closeButton.imagePosition = .imageOnly
        closeButton.isBordered = false
        closeButton.contentTintColor = .secondaryLabelColor
        closeButton.refusesFirstResponder = true
        closeButton.target = self
        closeButton.action = #selector(closePressed(_:))
        closeButton.translatesAutoresizingMaskIntoConstraints = false
        addSubview(closeButton)
        titleCenterY = titleLabel.centerYAnchor.constraint(equalTo: centerYAnchor)
        titleTop = titleLabel.topAnchor.constraint(equalTo: topAnchor, constant: 2)
        NSLayoutConstraint.activate([
            titleLabel.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 3),
            titleLabel.trailingAnchor.constraint(lessThanOrEqualTo: closeButton.leadingAnchor, constant: -1),
            titleCenterY,
            detailLabel.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 3),
            detailLabel.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor, constant: -2),
            detailLabel.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -2),
            closeButton.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -2),
            closeButton.centerYAnchor.constraint(equalTo: titleLabel.centerYAnchor),
            closeButton.widthAnchor.constraint(equalToConstant: 14),
            closeButton.heightAnchor.constraint(equalToConstant: 16),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported for this view") }

    override func layout() {
        super.layout()
        let available = max(0, bounds.width - 3 - 1 - 14 - 2)
        let font = titleLabel.font ?? .systemFont(ofSize: 11, weight: .semibold)
        let width = (fullTitle as NSString).size(withAttributes: [.font: font]).width
        let wanted = width <= available || shortTitle.isEmpty ? fullTitle : shortTitle
        if titleLabel.stringValue != wanted { titleLabel.stringValue = wanted }
    }

    override var wantsUpdateLayer: Bool { true }

    override func updateLayer() {
        layer?.borderWidth = 1.5
        layer?.borderColor = (isCurrent ? NSColor.controlAccentColor : .secondaryLabelColor).cgColor
        layer?.backgroundColor = (isCurrent ? NSColor.controlAccentColor.withAlphaComponent(0.15) : NSColor.clear).cgColor
    }

    @objc private func closePressed(_ sender: Any?) { onClose?() }

    func performClick(_ sender: Any?) { onSelect?() }

    override func mouseDown(with event: NSEvent) { mouseDownPoint = event.locationInWindow }

    override func mouseUp(with event: NSEvent) {
        guard mouseDownPoint != nil else { return }
        mouseDownPoint = nil
        if bounds.contains(convert(event.locationInWindow, from: nil)) { onSelect?() }
    }

    override func mouseDragged(with event: NSEvent) {
        guard let start = mouseDownPoint, let dragSource else { return }
        let point = event.locationInWindow
        guard hypot(point.x - start.x, point.y - start.y) >= 4,
              let bitmap = bitmapImageRepForCachingDisplay(in: bounds) else { return }
        mouseDownPoint = nil
        cacheDisplay(in: bounds, to: bitmap)
        let image = NSImage(size: bounds.size)
        image.addRepresentation(bitmap)
        let writer = NSPasteboardItem()
        writer.setString(terminalID, forType: WorkspaceWindowController.dragType)
        let item = NSDraggingItem(pasteboardWriter: writer)
        item.setDraggingFrame(bounds, contents: image)
        beginDraggingSession(with: [item], event: event, source: dragSource)
    }

    override func hitTest(_ point: NSPoint) -> NSView? {
        let local = convert(point, from: superview)
        guard bounds.contains(local) else { return nil }
        return closeButton.frame.contains(local) ? closeButton : self
    }

    override func menu(for event: NSEvent) -> NSMenu? { onMenu?() }
}

/// A sidebar label with an optional background that opts out of vibrancy.
@MainActor
final class WorkspaceSidebarLabel: NSTextField {
    var chip: NSColor? {
        didSet { if chip != oldValue { needsDisplay = true } }
    }

    override var allowsVibrancy: Bool { chip == nil && super.allowsVibrancy }

    func setProjectBackground(_ background: NSColor?, defaultTextColor: NSColor = .labelColor, defaultChip: NSColor? = nil) {
        chip = background ?? defaultChip
        textColor = background == nil ? defaultTextColor : WorkspaceProjectTitleColors.foreground
    }

    override func draw(_ dirtyRect: NSRect) {
        if let chip, !stringValue.isEmpty {
            chip.setFill()
            NSBezierPath(roundedRect: bounds, xRadius: 3, yRadius: 3).fill()
        }
        super.draw(dirtyRect)
    }
}
