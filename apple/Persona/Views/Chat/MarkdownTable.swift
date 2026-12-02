import MarkdownUI
import SwiftUI
import UIKit
import PersonaWire

/// How wide each column of a Markdown table is drawn. MarkdownUI lays a table out as a Grid, every column as wide as
/// its widest cell; in a reply that ran a long Chinese column off the screen with nothing saying it scrolls. A table that
/// fits draws each column between a narrowest and its widest cell on one line, and the Grid shares the width it gets
/// between them in the same layout, the way a stack shares it: the long columns share what is left and wrap. Where there
/// is room, a column's narrowest keeps its figures (`6,120 / 14,800`) and short lines (`about 0.8 h`) whole and leaves a
/// column of sentences a few words' width, so the sentences wrap and the numbers do not; where there is not, only its
/// longest word stays whole. Only when even that does not fit does the table scroll, each column then fixed at its
/// one-line width, capped.
///
/// Nothing here depends on the width a table had in an earlier layout (#21184): the columns are worked out from the
/// table's words alone, and the width they share is the one the Grid is offered. When the columns waited for the width
/// to come back from a first layout, the table inside its sideways scroll view kept the size it measured then: on a
/// phone, a table drawn at the wrong widths ran off the right edge and was cut under a row.
nonisolated struct TablePlan: Equatable {
    /// The text width of each column, at least and at most (equal when the table scrolls).
    var minimum: [CGFloat]
    var maximum: [CGFloat]
    var scrolls: Bool

    /// A column's width when the table has to scroll anyway: long text wraps there.
    static let scrollCap: CGFloat = 220
    /// A cell's horizontal padding, both sides, and the rule between two cells.
    static let cellPadding: CGFloat = 16
    static let border: CGFloat = 1

    /// What a table of `columns` columns takes beside its words: the cells' padding and rules, and the outer ones.
    static func chrome(columns: Int) -> CGFloat {
        CGFloat(columns) * (cellPadding + border) + border * 3
    }

    /// natural: each column's widest cell on one line; minimum: its longest piece that cannot wrap; whole: its widest
    /// piece kept on one line where there is room (`MarkdownTableText.Measure.whole`; empty: the minimum). available: the
    /// width for the columns' text (the cells' padding and borders already taken off), nil when not known yet (the table
    /// fits until it is, its figures whole).
    static func fit(natural: [CGFloat], minimum: [CGFloat], whole: [CGFloat] = [], available: CGFloat?) -> TablePlan {
        let n = natural.count
        let mins = (0..<n).map { min(minimum[$0], natural[$0]) }
        let kept = (0..<n).map { min(max(whole.indices.contains($0) ? whole[$0] : 0, mins[$0]), natural[$0]) }
        let widest = (0..<n).map { natural[$0] }
        guard let available else { return TablePlan(minimum: kept, maximum: widest, scrolls: false) }
        if kept.reduce(0, +) <= available { return TablePlan(minimum: kept, maximum: widest, scrolls: false) }
        if mins.reduce(0, +) <= available { return TablePlan(minimum: mins, maximum: widest, scrolls: false) }
        let fixed = (0..<n).map { max(mins[$0], min(natural[$0], scrollCap)) }
        return TablePlan(minimum: fixed, maximum: fixed, scrolls: true)
    }
}

/// A table's cells as text, measured: what `TablePlan` needs, from the table's Markdown.
nonisolated enum MarkdownTableText {
    struct Measure: Sendable {
        var natural: [CGFloat]
        var minimum: [CGFloat]
        /// Each column's narrowest where there is room: its lines of figures (`6,120 / 14,800`, `0.5–1.5`, `40%`) and
        /// lines no wider than `shortLine` ems (`about 0.8 h`) whole, and a column of sentences at least `sentenceLine`
        /// ems (or its widest cell), so it wraps into lines and not into single characters.
        var whole: [CGFloat] = []
        /// Each column's alignment (`alignments`).
        var alignments: [TextAlignment] = []
    }

    /// The widest line, in ems of the cell font, that is kept whole where there is room.
    static let shortLine: CGFloat = 6
    /// The narrowest a column of sentences is drawn where there is room, in ems: a label wraps between its words, not after
    /// its first character.
    static let sentenceLine: CGFloat = 5

    private static let memo = TextMemo<Measure>(limit: 200)

    /// The rows of a GFM table (header first, the delimiter row left out), cells without their inline markers.
    static func rows(_ markdown: String, preservingInline: Bool = false) -> [[String]] {
        var rows: [[String]] = []
        let lines = markdown.split(separator: "\n").map({ $0.trimmingCharacters(in: .whitespaces) }).filter { $0.hasPrefix("|") }
        for (index, line) in lines.enumerated() {
            var cells: [String] = []
            var cur = ""
            var escaped = false
            for ch in line.dropFirst() {
                if escaped {
                    // The pipe escape belongs to the table, not the inline text (inside code it would be literal).
                    if preservingInline, ch != "|" { cur.append("\\") }
                    cur.append(ch); escaped = false; continue
                }
                if ch == "\\" { escaped = true; continue }
                if ch == "|" { cells.append(cur); cur = ""; continue }
                cur.append(ch)
            }
            if !cur.trimmingCharacters(in: .whitespaces).isEmpty { cells.append(cur) }
            let trimmed = cells.map { $0.trimmingCharacters(in: .whitespaces) }
            if index == 1, trimmed.allSatisfy({ !$0.isEmpty && $0.allSatisfy { ":-".contains($0) } }) { continue } // | --- | :-: |
            rows.append(preservingInline ? trimmed : trimmed.map(plain))
        }
        return rows
    }

    /// Each column's alignment, from the table's delimiter row as GFM reads it: `--:` trailing, `:-:` centered, `:--` and
    /// `---` leading. The Grid MarkdownUI draws a table in aligns its columns so, but `FittedTableCell` gives every cell
    /// its column's whole width, so the cell aligns its words itself. Empty when there is no delimiter row.
    static func alignments(_ markdown: String) -> [TextAlignment] {
        for line in markdown.split(separator: "\n") {
            var t = line.trimmingCharacters(in: .whitespaces)
            guard t.contains("-"), t.allSatisfy({ "|-: \t".contains($0) }) else { continue }
            if t.hasPrefix("|") { t.removeFirst() }
            if t.hasSuffix("|") { t.removeLast() }
            let cells = t.split(separator: "|", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }
            guard cells.allSatisfy({ $0.contains("-") }) else { continue }
            return cells.map { c in
                switch (c.hasPrefix(":"), c.hasSuffix(":")) {
                case (true, true): .center
                case (false, true): .trailing
                default: .leading
                }
            }
        }
        return []
    }

    /// `**a**`, `` `b` ``, `[c](u)`, `<u>` → the words shown; `<br>` a line break, as MarkdownUI draws it.
    static func plain(_ s: String) -> String {
        var t = s.replacingOccurrences(of: #"\[([^\]]*)\]\([^)]*\)"#, with: "$1", options: .regularExpression)
        t = t.replacingOccurrences(of: #"<br\s*/?>"#, with: "\n", options: [.regularExpression, .caseInsensitive])
        t = t.replacingOccurrences(of: #"<(https?://[^>]*)>"#, with: "$1", options: .regularExpression)
        for m in ["**", "__", "`", "~~"] { t = t.replacingOccurrences(of: m, with: "") }
        return t
    }

    /// Natural and minimum widths per column at the cell font (`fontSize`, the header semibold, digits tabular as the
    /// cells draw them), and the columns' alignments. A cell broken by `<br>` is as wide as its widest line.
    static func measure(_ markdown: String, fontSize: CGFloat) -> Measure {
        memo("\(fontSize)\n" + markdown) { _ in
            let rows = rows(markdown)
            let n = rows.map(\.count).max() ?? 0
            let body = UIFont.monospacedDigitSystemFont(ofSize: fontSize, weight: .regular)
            let head = UIFont.monospacedDigitSystemFont(ofSize: fontSize, weight: .semibold)
            func width(_ s: String, _ f: UIFont) -> CGFloat { ceil((s as NSString).size(withAttributes: [.font: f]).width) + 2 }
            var natural = Array(repeating: CGFloat(0), count: n), minimum = natural, whole = natural
            for (r, row) in rows.enumerated() {
                for (c, cell) in row.enumerated() where c < n {
                    let f = r == 0 ? head : body
                    natural[c] = max(natural[c], width(cell, f))
                    // What cannot wrap: a short header whole, else the longest ASCII word (CJK wraps between characters).
                    let header = r == 0 && cell.count <= 8
                    let piece = min(width(header ? cell : longestWord(cell), f), 160)
                    minimum[c] = max(minimum[c], piece)
                    // What stays on one line where there is room: each of its lines that is figures or short.
                    for line in cell.split(separator: "\n").map(String.init) {
                        let w = width(line, f)
                        let kept = header || figures(line) || w <= shortLine * fontSize + 2 ? min(w, 160) : piece
                        whole[c] = max(whole[c], kept)
                    }
                    whole[c] = max(whole[c], piece)
                }
            }
            for c in 0..<n { whole[c] = max(whole[c], min(natural[c], sentenceLine * fontSize)) }
            return Measure(natural: natural, minimum: minimum, whole: whole, alignments: alignments(markdown))
        }
    }

    /// A line of figures: digits with the signs and units that go with them (`6,120 / 14,800`, `0.5–1.5`, `-3.2%`,
    /// `18℃`, `$1,200`), no words.
    static func figures(_ line: String) -> Bool {
        line.contains(where: \.isNumber) && line.allSatisfy { ch in
            ch.isNumber || ch.isWhitespace || (ch.isASCII && (ch.isPunctuation || ch.isSymbol)) || "–—×÷±℃℉°%¥€£‰".contains(ch)
        }
    }

    private static func longestWord(_ s: String) -> String {
        var best = "", cur = ""
        for ch in s {
            if ch.isASCII && !ch.isWhitespace { cur.append(ch); continue }
            if cur.count > best.count { best = cur }
            cur = ch.isWhitespace ? "" : String(ch) // a CJK character stands alone
            if cur.count > best.count { best = cur }
            cur = ""
        }
        return cur.count > best.count ? cur : best
    }
}

/// One table's preparation, retained across geometry and scroll updates. Check the parsed content before rendering
/// it back to Markdown; the shared width memo otherwise saves measurement but still serializes the table every time.
/// Keep only the current content and font's measurement. Font changes reuse the source, content changes replace it.
@MainActor
final class MarkdownTablePreparation {
    private var content: MarkdownContent?
    private var markdown = ""
    private var fontSize: CGFloat?
    private var measured: MarkdownTableText.Measure?
    private let render: (MarkdownContent) -> String
    private let measureText: (String, CGFloat) -> MarkdownTableText.Measure

    init(render: @escaping (MarkdownContent) -> String = { $0.renderMarkdown() },
         measure: @escaping (String, CGFloat) -> MarkdownTableText.Measure = { MarkdownTableText.measure($0, fontSize: $1) }) {
        self.render = render
        self.measureText = measure
    }

    func measure(_ content: MarkdownContent, fontSize: CGFloat) -> MarkdownTableText.Measure {
        _ = source(content)
        if self.fontSize == fontSize, let measured { return measured }
        let result = measureText(markdown, fontSize)
        self.fontSize = fontSize
        measured = result
        return result
    }

    private func source(_ content: MarkdownContent) -> String {
        if self.content != content {
            markdown = render(content)
            self.content = content
            measured = nil
        }
        return markdown
    }
}

extension EnvironmentValues {
    /// How wide each column of the table being drawn may be (`TablePlan`); nil outside a fitted table.
    @Entry var tableColumns: TablePlan? = nil
    /// How each column of the table being drawn aligns its words (`MarkdownTableText.alignments`).
    @Entry var tableColumnAlignments: [TextAlignment] = []
}

/// The reply theme's table, fitted to the width it gets (`TablePlan`). One that fits is drawn as it is, the Grid sharing
/// the width between its columns in the same layout, as tall as its rows; one that cannot fit scrolls sideways, its
/// columns fixed, and its right edge fades while there is more to see (accessibility id `table-more`).
struct FittedTable: View {
    let config: BlockConfiguration
    @ScaledMetric(relativeTo: .body) private var fontSize: CGFloat = Theme.Level.body.size * 0.88 * Theme.Font.scale
    /// The width it was last drawn at, which picks its columns' narrowest (`TablePlan`); nil before it has been drawn.
    /// Wrong for a layout (a width that moved), the Grid still fits the columns to the width it is offered.
    @State private var width: CGFloat?
    @State private var atEnd = false
    @State private var preparation = MarkdownTablePreparation()

    /// The width the last table was drawn at, for a new one's first layout: MarkdownUI makes a table anew whenever its
    /// words change (a streamed reply's, every few characters), and one would otherwise be drawn once with its figures
    /// whole, or as one that fits, before the width it is drawn at said otherwise. Set by tests to draw where they measure.
    static var recentWidth: CGFloat?

    /// Its rules and rows' backgrounds (also the picture of it in a message being selected, `ReplyTable`).
    static func drawn(_ label: some View) -> some View {
        label
            .markdownTableBorderStyle(.init(color: Color.primary.opacity(0.14)))
            .markdownTableBackgroundStyle(.alternatingRows(Color.clear, Color.primary.opacity(0.035), header: Color.primary.opacity(0.07)))
    }

    var body: some View {
        #if DEBUG || PERF_SIGNPOST
        let _ = PerfTrace.body("FittedTable")
        #endif
        let measure = preparation.measure(config.content, fontSize: fontSize)
        let chrome = TablePlan.chrome(columns: measure.natural.count)
        let plan = TablePlan.fit(natural: measure.natural, minimum: measure.minimum, whole: measure.whole,
                                 available: (width ?? Self.recentWidth).map { $0 - chrome })
        let table = Self.drawn(config.label)
            .environment(\.tableColumns, plan)
            .environment(\.tableColumnAlignments, measure.alignments)
            .liftTableSize() // its room in the text view over a lifted copy's words
        Group {
            if plan.scrolls {
                // Its columns are fixed, so what the scroll view measured of it holds until its words change. As tall as its
                // rows whatever height it is offered, as the theme's paragraphs are: a sideways scroll view takes less when
                // offered less, and the table was cut under a row while the paragraph after it was drawn whole (#10012).
                ScrollView(.horizontal, showsIndicators: false) { table }
                    .fixedSize(horizontal: false, vertical: true)
                    // What shows of it, not offset + container: on an iPad the chat's scroll views run on under the sidebar,
                    // inset by it, and the container leaves that out, so the fade stayed at the end (#5737).
                    .onScrollGeometryChange(for: Bool.self) { g in g.visibleRect.maxX >= g.contentSize.width - 4 } action: { _, end in
                        atEnd = end
                    }
                    .mask {
                        HStack(spacing: 0) {
                            Color.black
                            if !atEnd {
                                LinearGradient(colors: [.black, .black.opacity(0.15)], startPoint: .leading, endPoint: .trailing).scaledFrame(width: Theme.Size.wellL)
                            }
                        }
                    }
                    .overlay(alignment: .trailing) {
                        if !atEnd {
                            Color.clear // the fade says it; this says it to VoiceOver (a chevron here sat on the last column's words)
                                .scaledFrame(width: Theme.Size.wellL)
                                .allowsHitTesting(false)
                                .accessibilityElement()
                                .accessibilityLabel("Table scrolls horizontally")
                                .accessibilityIdentifier("table-more")
                        }
                    }
            } else {
                // No scroll view: one measures its content once and keeps that size while the width it shares changes,
                // which cut a table that grew taller as its columns narrowed (#21184). As tall as its rows (#10012).
                OfferedWidth { table }
            }
        }
        // Both are as wide as they are offered, so the width it was drawn at never depends on it; set only when it moves.
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { drawn in
            Self.recentWidth = drawn
            if width.map({ abs($0 - drawn) >= 0.5 }) ?? true { width = drawn }
        }
        .markdownMargin(top: 4, bottom: 12)
    }
}

/// Exactly as wide as it is offered and as tall as its content (`FittedTable` drawn as it is). A table drawn so before
/// it is known not to fit is wider than that: reported as it is, it made the reply around it as wide, paragraphs and
/// all, and then it fitted the reply it had widened, so it never scrolled. Offered no width, it is its content's size.
private struct OfferedWidth: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let content = subviews.first else { return .zero }
        let size = content.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        guard let width = proposal.width, width.isFinite else { return size }
        return CGSize(width: width, height: size.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}

/// A cell of `FittedTable`: within its column's bounds (`TablePlan`), wrapping inside them, its words aligned as the
/// delimiter row says (`| --: |` trailing, `| :-: |` centered), digits tabular so the numbers in a column line up.
struct FittedTableCell: View {
    @Environment(\.tableColumns) private var columns
    @Environment(\.tableColumnAlignments) private var alignments
    @Environment(\.replyTranslationEntry) private var translation
    let config: TableCellConfiguration
    /// Original and Translation (`personaBilingual`): the cell's translation under its words.
    var translated = false

    var body: some View {
        let alignment = config.column < alignments.count ? alignments[config.column] : .leading
        let place: Alignment = switch alignment {
        case .leading: .leading
        case .center: .center
        case .trailing: .trailing
        }
        let words = config.label
            .markdownTextStyle {
                FontSize(.em(0.88))
                FontDigitVariant(.monospaced)
                if config.row == 0 { FontWeight(.semibold) }
            }
            .relativeLineSpacing(.em(0.15))
            .multilineTextAlignment(alignment)
        let horizontal: HorizontalAlignment = switch alignment {
        case .leading: .leading
        case .center: .center
        case .trailing: .trailing
        }
        let label = TranslatedCell(words: words, translation: translated ? translation : nil, content: config.content, alignment: horizontal)
        Group {
            if let columns, config.column < columns.minimum.count {
                // The Grid gives every cell of a column the same width between these: the column's whole width, so the
                // cell aligns its words itself.
                label.frame(minWidth: columns.minimum[config.column], maxWidth: columns.maximum[config.column], alignment: place)
            } else {
                MaxWidthLayout(max: 280) { label } // a table cell outside a fitted table
            }
        }
        .padding(.horizontal, TablePlan.cellPadding / 2)
        .padding(.vertical, Theme.Space.sm)
    }
}

/// A table cell's words, and in Original and Translation its translation under them (`ReplyTranslationSlotView`), in
/// the cell's own size and alignment.
private struct TranslatedCell<Words: View>: View {
    let words: Words
    let translation: ReplyTranslationEntry?
    let content: MarkdownContent
    let alignment: HorizontalAlignment

    var body: some View {
        if let translation, let id = ReplyTranslationText.slotID(in: content.renderMarkdown()) {
            VStack(alignment: alignment, spacing: Theme.Space.xxs) {
                words
                ReplyTranslationSlotView(entry: translation, id: id)
                    .markdownTextStyle { FontSize(.em(0.88)) }
            }
        } else {
            words
        }
    }
}
