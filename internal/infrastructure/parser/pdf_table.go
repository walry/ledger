package parser

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/ledongthuc/pdf"

	"github.com/walry/ledger/internal/domain/report"
)

// 本文件负责把 PDF 页面的字符坐标还原成表格。
//
// 财报 PDF 用 GetPlainText 只能拿到没有列结构的文本流（每个单元格落在独立行），
// 因此这里改用 pdf.Page.Content() 拿逐字符坐标：先按 Y 聚成行，再按 X 跳变切成
// 单元格，最后依据表头或金额右对齐位置把单元格落到固定列上。
const (
	// pdfRowYTolerance 是同一行内字符 Y 坐标的容差（pt）。
	// 排版会给同一行的标签与金额留下不到 1pt 的抖动。
	pdfRowYTolerance = 2.0
	// pdfCellXGap 是判定「换到下一个单元格」的 X 跳变阈值（pt）。
	// 同一单元格内的字符抖动约 0.1pt，列间距通常大于 10pt。
	pdfCellXGap = 3.0
	// pdfMinTableRows 是判定为表格块的最少行数。
	pdfMinTableRows = 3
	// pdfMinAmountRows 是判定为表格块的最少「含金额行」数。
	pdfMinAmountRows = 2
	// pdfColumnMergeGap 是判定「同一列」的最大横向间隙（pt）。
	// 同列数值的估计区间必然重叠；列间空白通常远大于该值。
	pdfColumnMergeGap = 12.0
	// pdfWrapGapRatio 是判定「被换行拆开」的间距上限，相对正常行距的倍数。
	// 单元格内换行只有 1.3 倍字号左右，远小于正常行距（约 1.9 倍字号）。
	pdfWrapGapRatio = 0.8
	// pdfCellJoinGap 是同一列内相邻文字片段的最大间隙（pt），用于把被字距拆开的
	// 标签接回去。引号、括号的字宽估算偏小，间隙会到 15pt 左右。
	pdfCellJoinGap = 20.0
	// pdfHeaderMergeGap 是把被逐字拆开的表头拼回去的最大间隙（pt）。
	// 表头「2025年 12月 31日」每个片段只隔 2~5pt，却已经超过 pdfCellXGap。
	pdfHeaderMergeGap = 6.0
)

// pdfCell 是行内的一个单元格。
type pdfCell struct {
	x     float64 // 左边界
	right float64 // 估计右边界（用于识别右对齐的金额列）
	size  float64 // 字号，用于估计文本宽度
	text  string
}

// pdfColumn 是数据列的横向范围（由数值单元格的右对齐位置推导）。
type pdfColumn struct {
	left  float64
	right float64
}

// pdfRow 是页内按 Y 聚出的一行。
type pdfRow struct {
	y     float64
	cells []pdfCell
}

// text 返回整行拼接文本，用于判断标题行/表头。
func (r pdfRow) text() string {
	parts := make([]string, 0, len(r.cells))
	for _, c := range r.cells {
		parts = append(parts, c.text)
	}
	return strings.Join(parts, " ")
}

// pdfTableLayout 描述一个表格块的列布局，供跨页续页复用。
type pdfTableLayout struct {
	caption    string
	headers    []string
	boundaries []float64 // 列边界（单元格左边界大于边界则进入下一列）
}

var (
	// rePDFAmount 匹配表格中的金额单元格（含千分位、小数、括号负数）。
	rePDFAmount = regexp.MustCompile(`^[（(]?[￥¥]?-?[0-9][0-9,，]*(?:\.[0-9]+)?[）)]?$`)
	// rePDFValue 匹配需要独立成列的数值单元格（金额、比率）。
	rePDFValue = regexp.MustCompile(`^[（(]?[￥¥]?-?[0-9][0-9,，]*(?:\.[0-9]+)?%?[）)]?$`)
	// rePDFHeaderKeyword 匹配表头单元格的常见字样。
	rePDFHeaderKeyword = regexp.MustCompile(`期末|期初|年末|年初|本期|上期|本年|上年|金额|余额|项目|行次|附注|科目`)
	// rePDFStatementTitle 匹配三大报表标题。
	rePDFStatementTitle = regexp.MustCompile(`资产负债表|利润表|损益表|现金流量表`)
	// rePDFTitlePrefix 去掉标题前的编号，如 "1、" / "（一）" / "1."。
	rePDFTitlePrefix = regexp.MustCompile(`^\s*(?:[0-9]+\s*[、.．]|（[一二三四五六七八九十]+）|\([一二三四五六七八九十]+\)|[一二三四五六七八九十]+、)\s*`)
	// rePDFLabelHeader 匹配「显然的标签列表头」，如「项目」「科目」「行次」。
	rePDFLabelHeader = regexp.MustCompile(`^(?:项目|科目|项目名称|项目及明细|行次)$`)
	// rePDFNoteRef 匹配附注/行次列的引用编号（「五、」「十六、3」「32」）。
	// 必须整串匹配，避免把「一、营业总收入」这类真标签当成编号。
	rePDFNoteRef = regexp.MustCompile(`^(?:[一二三四五六七八九十]+、?[0-9]{0,3}|[0-9]{1,3}|[（(][0-9一二三四五六七八九十]{1,3}[）)])$`)
	// rePDFGroupLabel 匹配分组标题/小节标题（「一、」「（二）」「1.」开头）。
	// 这类行是独立的标签行，即使紧接着上一行也不能当成换行碎片。
	rePDFGroupLabel = regexp.MustCompile(`^(?:[0-9]+\s*[、.．]|（[一二三四五六七八九十]+）|\([一二三四五六七八九十]+\)|[一二三四五六七八九十]+、)`)
)

// pdfFrag 是页面上的一个字符片段。
type pdfFrag struct {
	x, y  float64
	size  float64
	s     string
	index int
}

// extractPDFRows 把一页的字符坐标还原成按从上到下排序的文本行。
func extractPDFRows(content pdf.Content) []pdfRow {
	frags := make([]pdfFrag, 0, len(content.Text))
	for i, t := range content.Text {
		s := sanitizePDFText(t.S)
		if s == "" {
			continue
		}
		frags = append(frags, pdfFrag{
			x: t.X, y: t.Y, size: t.FontSize,
			s: s, index: i,
		})
	}
	if len(frags) == 0 {
		return nil
	}
	sort.SliceStable(frags, func(a, b int) bool { return frags[a].y > frags[b].y })

	rows := make([]pdfRow, 0, 64)
	for _, f := range frags {
		if n := len(rows); n > 0 && absFloat(rows[n-1].y-f.y) <= pdfRowYTolerance {
			rows[n-1].cells = appendPDFFrag(rows[n-1].cells, f)
			continue
		}
		rows = append(rows, pdfRow{y: f.y, cells: appendPDFFrag(nil, f)})
	}
	for i := range rows {
		for j := range rows[i].cells {
			rows[i].cells[j].text = strings.TrimSpace(rows[i].cells[j].text)
			// 有些 PDF（如字宽为 0 的中文年报）逐字给出同一个文本矩阵位置，
			// 因此右边界要按整段文字宽度估算，而不是取最后一个字的值。
			cell := &rows[i].cells[j]
			cell.right = cell.x + pdfTextWidth(cell.text, cell.size)
		}
	}
	rows = mergeWrappedPDFRows(rows)
	// 单元格按 X 排序：解析库给出的字符流顺序不等于版面顺序（含附注列的报表里
	// 「1」「五、」常排在标签之前），不排序会让附注号被当成标签。
	for i := range rows {
		sort.SliceStable(rows[i].cells, func(a, b int) bool { return rows[i].cells[a].x < rows[i].cells[b].x })
	}
	return rows
}

// appendPDFFrag 把片段并入当前行：与前一个单元格末尾的间隙超过阈值则新起一个单元格。
//
// 不能按「左边界差值」判断：年报 PDF 常把「2024 年度」拆成两段相邻文字，
// 左边界差有 20pt，但首尾相接其实属于同一个单元格。
func appendPDFFrag(cells []pdfCell, f pdfFrag) []pdfCell {
	if n := len(cells); n > 0 {
		last := cells[n-1]
		right := last.x + pdfTextWidth(strings.TrimSpace(last.text), last.size)
		if f.x >= last.x-pdfCellXGap && f.x <= right+pdfCellXGap {
			cells[n-1].text += f.s
			return cells
		}
	}
	return append(cells, pdfCell{x: f.x, size: f.size, text: f.s})
}

// mergeWrappedPDFRows 把被换行拆散的行还原成逻辑行。
//
// 中文长标签放不进标签列时会换到下一行，而金额行的基线比标签低几 pt，
// 于是同一个单元格被拆成三行：
//
//	1.持续经营净利润（净亏损以“－”          ← 标签前半
//	33,193,460,484.32  31,520,777,582.15    ← 金额（基线低 6pt，独立成行）
//	号填列）                                 ← 标签后半
//
// 单元格内换行只有 1.3 倍字号左右，明显小于正常行距（约 1.9 倍字号），
// 用页内行距的中位数标定阈值即可区分「换行」与「下一行」。
func mergeWrappedPDFRows(rows []pdfRow) []pdfRow {
	if len(rows) < 2 {
		return rows
	}
	limit := pdfWrapGapThreshold(rows)
	merged := make([]pdfRow, 0, len(rows))
	for _, row := range rows {
		if n := len(merged); n > 0 && isPDFWrapFragment(merged[n-1], row, limit) {
			merged[n-1] = appendPDFRowFragment(merged[n-1], row)
			continue
		}
		merged = append(merged, row)
	}
	return merged
}

// pdfWrapGapThreshold 返回判定「换行」的最大行间距（pt），按页内正常行距标定。
func pdfWrapGapThreshold(rows []pdfRow) float64 {
	if pitch := pdfRowPitch(rows); pitch > 0 {
		return pitch * pdfWrapGapRatio
	}
	// 页内没有足够的行距样本（只有一个表格块时）时按字号估计单倍行距。
	size := 0.0
	for _, row := range rows {
		for _, c := range row.cells {
			if c.size > size {
				size = c.size
			}
		}
	}
	if size <= 0 {
		size = 9
	}
	return size * 1.4
}

// pdfRowPitch 估计正常行距：取相邻两个「含数值行」间距的中位数。
//
// 只用含数值的行参与估计：换行产生的碎片行没有数值，金额行又紧贴标签，
// 混进来会把中位数拉低。
func pdfRowPitch(rows []pdfRow) float64 {
	gaps := make([]float64, 0, len(rows))
	for i := 1; i < len(rows); i++ {
		if !rowHasValue(rows[i-1]) || !rowHasValue(rows[i]) {
			continue
		}
		if gap := rows[i-1].y - rows[i].y; gap > 0 {
			gaps = append(gaps, gap)
		}
	}
	if len(gaps) < 2 {
		return 0
	}
	sort.Float64s(gaps)
	return gaps[len(gaps)/2]
}

// isPDFWrapFragment 判断 frag 是否为 prev 这一行换行拆出的碎片。
func isPDFWrapFragment(prev, frag pdfRow, limit float64) bool {
	if len(prev.cells) == 0 || len(frag.cells) == 0 {
		return false
	}
	if gap := prev.y - frag.y; gap <= 0 || gap > limit {
		return false
	}
	// 报表标题自成一行，永远不能被并进上一行。
	if pdfStatementTitle(frag.text()) != "" {
		return false
	}
	if rowHasValue(frag) {
		// 只有数值的行：金额基线常比标签低几 pt，随标签一起并回去。
		return !rowHasLabel(frag)
	}
	// 只有标签文字的行：必须接在带标签的上一行之后，且不能是分组标题。
	return rowHasLabel(prev) && !isPDFGroupLabel(rowLabelText(frag))
}

// isPDFGroupLabel 判断标签是否不像换行碎片：分组标题、小节标题都以编号或冒号收尾。
func isPDFGroupLabel(label string) bool {
	label = strings.TrimSpace(label)
	if label == "" {
		return true
	}
	if strings.HasSuffix(label, "：") || strings.HasSuffix(label, ":") {
		return true
	}
	return rePDFGroupLabel.MatchString(label)
}

// appendPDFRowFragment 把碎片行并入上一行。
func appendPDFRowFragment(prev, frag pdfRow) pdfRow {
	if rowHasValue(frag) {
		// 整个数值行并回来：按 X 重新排序，保持「左标签右金额」。
		prev.cells = append(prev.cells, frag.cells...)
		sort.SliceStable(prev.cells, func(i, j int) bool { return prev.cells[i].x < prev.cells[j].x })
		return prev
	}
	// 标签续行：接在最后一个文字单元格之后。标签本身也可能被切成多段
	// （引号、括号处字距偏大），必须接在末段而不是首段。
	if i := lastTextCellIndex(prev.cells); i >= 0 {
		prev.cells[i].text += rowLabelText(frag)
		c := prev.cells[i]
		prev.cells[i].right = c.x + pdfTextWidth(strings.TrimSpace(c.text), c.size)
	}
	return prev
}

// lastTextCellIndex 返回最后一个文字单元格的下标（数值单元格不算）。
func lastTextCellIndex(cells []pdfCell) int {
	for i := len(cells) - 1; i >= 0; i-- {
		if !isPDFValueCell(cells[i].text) {
			return i
		}
	}
	return -1
}

// rowHasValue 判断行内是否含数值单元格。
func rowHasValue(row pdfRow) bool {
	for _, c := range row.cells {
		if isPDFValueCell(c.text) {
			return true
		}
	}
	return false
}

// rowHasLabel 判断行内是否含文字单元格。
func rowHasLabel(row pdfRow) bool {
	return rowLabelText(row) != ""
}

// rowLabelText 拼接行内的文字单元格，得到标签文本。
func rowLabelText(row pdfRow) string {
	var b strings.Builder
	for _, c := range row.cells {
		if isPDFValueCell(c.text) {
			continue
		}
		b.WriteString(c.text)
	}
	return b.String()
}

// sanitizePDFText 去掉解析库给出的行分隔符与未映射字形。
func sanitizePDFText(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\ufffd", "")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return s
}

// pdfTextWidth 估算文本宽度（pt）：CJK 按一个字宽，其余按半个字宽。
func pdfTextWidth(s string, fontSize float64) float64 {
	if fontSize <= 0 {
		fontSize = 9
	}
	var w float64
	for _, r := range s {
		if r > 0x2E80 {
			w += fontSize
			continue
		}
		w += fontSize * 0.5
	}
	return w
}

// isPDFAmountCell 判断单元格是否为金额。
func isPDFAmountCell(s string) bool {
	s = strings.TrimSpace(s)
	if !rePDFAmount.MatchString(s) {
		return false
	}
	runes := []rune(s)
	// 太短的纯数字更可能是年份、行次等噪声。
	if len(runes) < 4 {
		return false
	}
	return true
}

// isPDFAnchorCell 判断单元格能否作为列锚点。
//
// 只取长度足够的数值（金额或比率）：「-」「--」这类占位符在行内位置不稳定，
// 会把同一列拆成两个。
func isPDFAnchorCell(s string) bool {
	s = strings.TrimSpace(s)
	if len([]rune(s)) < 4 {
		return false
	}
	return rePDFValue.MatchString(s)
}

// isPDFValueCell 判断单元格是否为数值（金额或比率）。
func isPDFValueCell(s string) bool {
	s = strings.TrimSpace(s)
	if len([]rune(s)) < 2 {
		return false
	}
	return rePDFValue.MatchString(s)
}

// isPDFHeaderRow 判断一行是否像表头。
//
// 除「项目 ¦ 期末余额 ¦ 期初余额」这类多关键词行外，首格恰好是「项目」「科目」
// 且其余格不含金额的行也算表头（如「项目 ¦ 2024 ¦ 2023」）。
func isPDFHeaderRow(row pdfRow) bool {
	if len(row.cells) < 2 {
		return false
	}
	hits := 0
	for _, c := range row.cells {
		if rePDFHeaderKeyword.MatchString(c.text) && !isPDFAmountCell(c.text) {
			hits++
		}
	}
	if hits >= 2 {
		return true
	}
	if hits >= 1 && rePDFLabelHeader.MatchString(strings.TrimSpace(row.cells[0].text)) {
		return true
	}
	// 表头被逐字拆成多个单元格时（「项」「目」「附注」「2025年」「12月」「31日」），
	// 逐格匹配一个关键词都命不中，必须把整行文字拼回去再数一次。
	return pdfHeaderKeywordHits(row.text()) >= 2
}

// pdfHeaderKeywordHits 返回整行文字里表头关键词的出现次数（空格不计）。
func pdfHeaderKeywordHits(text string) int {
	compact := strings.Join(strings.Fields(text), "")
	return len(rePDFHeaderKeyword.FindAllString(compact, -1))
}

// pdfStatementTitle 返回行文本里的报表标题（已去编号与空白），没有则返回空串。
//
// 只有「几乎整行就是报表名」才算标题，避免把正文里顺带提到「资产负债表」的
// 句子（如「…尚未到期的应收款项融资」「…资产负债表日后事项」）当成标题。
func pdfStatementTitle(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || !rePDFStatementTitle.MatchString(s) {
		return ""
	}
	title := strings.Join(strings.Fields(rePDFTitlePrefix.ReplaceAllString(s, "")), "")
	if len([]rune(title)) > 20 {
		return ""
	}
	loc := rePDFStatementTitle.FindStringIndex(title)
	if loc == nil {
		return ""
	}
	// 报表名之外只允许出现修饰字（合并/母公司/（续）/单位：元…）。
	if rest := pdfTitleNoise.Replace(title[:loc[0]] + title[loc[1]:]); rest != "" {
		return ""
	}
	return title[:loc[1]]
}

// pdfTitleNoise 是报表名之外允许出现的修饰字（合并/母公司/（续）等）。
var pdfTitleNoise = strings.NewReplacer(
	"合并", "", "母公司", "", "续", "", "会企01表", "", "会合01表", "",
	"（", "", "）", "", "(", "", ")", "", "：", "", ":", "",
	"单位", "", "元", "", "人民币", "",
)

// blockCaption 在表格块上方寻找最近的报表标题。
func blockCaption(rows []pdfRow, start int) string {
	for i := start - 1; i >= 0 && i >= start-8; i-- {
		if title := pdfStatementTitle(rows[i].text()); title != "" {
			return title
		}
	}
	return ""
}

// isTableRow 判断一行是否可作为表格的一部分。
func isTableRow(row pdfRow) bool {
	if len(row.cells) < 2 {
		return false
	}
	if isPDFHeaderRow(row) {
		return true
	}
	amounts := 0
	for _, c := range row.cells[1:] {
		if isPDFAmountCell(c.text) {
			amounts++
		}
	}
	return amounts > 0
}

// extractPageTables 从一页中提取所有表格块。
//
// prev 是本页之前最近一个表格的布局，用于续页（没有表头时沿用列边界与标题）。
// pageNo 是该页的页码（从 1 起），写进表格以便回溯到源文件。
func extractPageTables(content pdf.Content, pageNo int, prev *pdfTableLayout) ([]report.Table, *pdfTableLayout) {
	rows := extractPDFRows(content)
	if len(rows) == 0 {
		return nil, prev
	}

	tables := make([]report.Table, 0, 2)
	layout := prev
	for i := 0; i < len(rows); {
		if !isTableRow(rows[i]) {
			i++
			continue
		}
		start := i
		end := i
		for end+1 < len(rows) {
			next := rows[end+1]
			if isTableRow(next) {
				end++
				continue
			}
			// 允许表格内出现只有标签、没有金额的行（如「流动资产：」），
			// 但报表标题行必须断开：否则上一张表的续页会把下一张表的标题并进块里，
			// 标题丢失后这一整块就归不到任何报表。
			if len(next.cells) == 1 && pdfStatementTitle(next.text()) == "" {
				end++
				continue
			}
			break
		}
		block := rows[start : end+1]
		table, nextLayout := buildTable(pageNo, block, blockCaption(rows, start), layout)
		if nextLayout != nil {
			// 表格可能因为行数/金额行太少被丢弃，但它识别到的标题与列布局仍属于
			// 这张报表，必须留给续页，否则续页会继承上一条语句的标题。
			layout = nextLayout
		}
		if table != nil {
			tables = append(tables, *table)
		}
		i = end + 1
	}
	if len(tables) == 0 {
		// 本页没有表格：续页链断开，避免标题与列布局继续向后传播。
		return nil, nil
	}
	return tables, layout
}

// buildTable 把一个行块转成表格值对象；不满足表格特征时返回 nil。
func buildTable(pageNo int, block []pdfRow, caption string, prev *pdfTableLayout) (*report.Table, *pdfTableLayout) {
	headerRow := -1
	for i, row := range block {
		if isPDFHeaderRow(row) {
			headerRow = i
			break
		}
	}
	// 数据列以金额的右对齐位置为准：表头单元格可能被拆开（「2024 年度」→
	// 「2024」「年度」），按表头边界切列会把列切歪。
	cols := buildColumns(block, headerRow)
	if len(cols) == 0 {
		return nil, nil
	}
	headers := columnNames(block, headerRow, cols, prev)
	boundaries := columnBoundaries(cols)
	// 只有「没有表头行」且列数与上一块一致的续页才沿用上一块表格的标题。
	// 列数不一致说明是另一张表（如所有者权益变动表），沿用标题会把它并进上一张报表。
	if caption == "" && headerRow < 0 && prev != nil && len(prev.headers) == len(headers) {
		caption = prev.caption
	}
	next := &pdfTableLayout{caption: caption, headers: headers, boundaries: boundaries}
	// 块太小或金额行不足时表格可以丢，但「标题+表头」识别到的布局要留给续页：
	// 报表首页常常只排下标题、表头和一两行数据。
	carry := headerRow >= 0 || caption != ""

	if len(block) < pdfMinTableRows {
		if carry {
			return nil, next
		}
		return nil, nil
	}

	amountRows := 0
	for _, row := range block {
		for _, c := range row.cells[1:] {
			if isPDFAmountCell(c.text) {
				amountRows++
				break
			}
		}
	}
	if amountRows < pdfMinAmountRows {
		if carry {
			return nil, next
		}
		return nil, nil
	}

	dataRows := make([][]string, 0, len(block))
	for i, row := range block {
		if i == headerRow {
			continue
		}
		cells := make([]string, len(headers))
		// rights 记录各列已填入文字的估计右边界，用来判断新片段是不是同一段文字被
		// 字距拆开的后半截（而不是左边一列的独立内容）。
		rights := make([]float64, len(headers))
		filled := 0
		for _, c := range row.cells {
			if c.text == "" {
				continue
			}
			idx := columnIndex(boundaries, c.x)
			if idx >= len(cells) {
				continue
			}
			// 标签列只接收文字标签。附注列（「附注」「行次」）紧贴标签列右侧，
			// 而列边界只按金额定，编号「五、」「32」会落进标签列：不剔掉的话
			// 「32」会把已经填好的「应付票据」顶掉，标签就变成一串数字。
			if idx == 0 && !isPDFLabelCell(c.text) {
				continue
			}
			switch {
			case cells[idx] == "":
				cells[idx] = c.text
				rights[idx] = c.right
				filled++
			case !isPDFValueCell(cells[idx]) && !isPDFValueCell(c.text) && c.x <= rights[idx]+pdfCellJoinGap:
				// 同一单元格的文字被字距拆成几段（如「信用减值损失（损失以」
				// 「-」「号填列）」），按顺序接回去，否则标签会截断。
				cells[idx] += c.text
				rights[idx] = c.right
			case !isPDFValueCell(cells[idx]) && isPDFValueCell(c.text):
				// 同一列里占位符（「-」）与真实数值重合时保留数值。
				cells[idx] = c.text
				rights[idx] = c.right
			}
		}
		if filled == 0 {
			continue
		}
		// 至少要有标签列，否则是页眉页脚之类的杂行。
		if strings.TrimSpace(cells[0]) == "" {
			continue
		}
		dataRows = append(dataRows, cells)
	}
	if len(dataRows) < pdfMinTableRows-1 {
		return nil, next
	}
	// 表头单元格被拆开时会多出空列，去掉不影响数据。
	headers, dataRows = dropEmptyColumns(headers, dataRows)

	table := report.NewTableAt(pageNo, caption, headers, dataRows)
	next.headers = headers
	return &table, next
}

// dropEmptyColumns 去掉除标签列外、所有行都为空的列。
func dropEmptyColumns(headers []string, rows [][]string) ([]string, [][]string) {
	if len(headers) < 3 {
		return headers, rows
	}
	keep := make([]int, 1, len(headers))
	keep[0] = 0
	for i := 1; i < len(headers); i++ {
		for _, row := range rows {
			if i < len(row) && strings.TrimSpace(row[i]) != "" {
				keep = append(keep, i)
				break
			}
		}
	}
	if len(keep) == len(headers) {
		return headers, rows
	}
	trimmedHeaders := make([]string, len(keep))
	for j, i := range keep {
		trimmedHeaders[j] = headers[i]
	}
	trimmedRows := make([][]string, len(rows))
	for k, row := range rows {
		cells := make([]string, len(keep))
		for j, i := range keep {
			if i < len(row) {
				cells[j] = row[i]
			}
		}
		trimmedRows[k] = cells
	}
	return trimmedHeaders, trimmedRows
}

// isPDFLabelCell 判断落在标签列的单元格能否作为标签（或标签片段）。
func isPDFLabelCell(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if isPDFValueCell(s) || rePDFNoteRef.MatchString(s) {
		return false
	}
	return true
}

// buildColumns 用数据行的数值单元格还原列。
//
// 同一列的数值右对齐，横向区间必然相互重叠；列与列之间则有明显的空白。
// 因此把所有数值区间投影到 X 轴、按空白切段，每一段就是一列。
// headerRow 行不参与：表头文字居中，与数据列的对齐方式不同。
func buildColumns(block []pdfRow, headerRow int) []pdfColumn {
	spans := make([]pdfColumn, 0, 16)
	for i, row := range block {
		if i == headerRow {
			continue
		}
		for _, c := range row.cells[1:] {
			if !isPDFAnchorCell(c.text) {
				continue
			}
			spans = append(spans, pdfColumn{left: c.x, right: c.right})
		}
	}
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].left < spans[j].left })

	cols := make([]pdfColumn, 0, 4)
	for _, s := range spans {
		n := len(cols)
		if n > 0 && s.left <= cols[n-1].right+pdfColumnMergeGap {
			if s.right > cols[n-1].right {
				cols[n-1].right = s.right
			}
			continue
		}
		cols = append(cols, pdfColumn{left: s.left, right: s.right})
	}
	return cols
}

// columnBoundaries 把「数据列的左右范围」换算成等价的列分界点。
func columnBoundaries(cols []pdfColumn) []float64 {
	boundaries := make([]float64, 0, len(cols))
	boundaries = append(boundaries, cols[0].left-1)
	for i := 1; i < len(cols); i++ {
		boundaries = append(boundaries, (cols[i-1].right+cols[i].left)/2)
	}
	return boundaries
}

// columnNames 用表头行给各列命名：落在同一列的多个表头单元格合并成一段文字。
func columnNames(block []pdfRow, headerRow int, cols []pdfColumn, prev *pdfTableLayout) []string {
	names := make([]string, len(cols)+1)
	names[0] = "项目"
	if headerRow >= 0 {
		cells := block[headerRow].cells
		// 表头被逐字拆开时（「2025年」「12月」「31日」各占一格），先拼回整段文字，
		// 否则一个表头会被分到好几列上，列名变成「1231月日」这种垃圾。
		if len(cells) > len(names) {
			cells = mergePDFHeaderCells(cells)
		}
		switch {
		// 表头一行一个单元格时直接按顺序对齐：数值列右对齐、表头居中或左对齐，
		// 两者边缘并不重合，纯几何判断容易把「2024」算进标签列。
		case len(cells) == len(names) && rePDFLabelHeader.MatchString(cells[0].text):
			for i := 1; i < len(cells); i++ {
				names[i] = cells[i].text
			}
		default:
			boundaries := columnBoundaries(cols)
			for _, c := range cells {
				// 表头被拆成多段时，按横向重叠面积归属列。
				idx := columnByOverlap(boundaries, c.x, c.right)
				if idx >= len(names) {
					continue
				}
				switch {
				case names[idx] == "":
					names[idx] = c.text
				case rePDFHeaderKeyword.MatchString(names[idx]):
					// 已有「期末余额」这类关键词，忽略追加的碎字。
				default:
					names[idx] = strings.TrimSpace(names[idx] + c.text)
				}
			}
		}
	}
	for i := range names {
		if names[i] != "" {
			continue
		}
		if prev != nil && len(prev.headers) == len(names) && prev.headers[i] != "" {
			names[i] = prev.headers[i]
			continue
		}
		if i == 0 {
			names[i] = "项目"
			continue
		}
		names[i] = "金额" + itoa(i)
	}
	return names
}

// mergePDFHeaderCells 把间隙极小的相邻表头单元格拼回一段文字。
func mergePDFHeaderCells(cells []pdfCell) []pdfCell {
	out := make([]pdfCell, 0, len(cells))
	for _, c := range cells {
		if n := len(out); n > 0 {
			last := &out[n-1]
			if c.x <= last.right+pdfHeaderMergeGap {
				last.text += c.text
				// 右边界取最后一个片段的估计值：拼接后重新按字数估算会偏小，
				// 把同一条表头的后半截（「31日」）漏在外面。
				last.right = c.right
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// columnByOverlap 返回与 [left,right] 横向重叠最多的列序号；完全无重叠时按中点归属。
//
// 表头与数据列的对齐方式不同（表头居中/左对齐、数值右对齐），所以既不能只看
// 中点也不能只看左边界，按重叠面积最稳。
func columnByOverlap(boundaries []float64, left, right float64) int {
	best, bestOverlap := 0, 0.0
	lo := math.Inf(-1)
	for i := 0; i <= len(boundaries); i++ {
		hi := math.Inf(1)
		if i < len(boundaries) {
			hi = boundaries[i]
		}
		if overlap := math.Min(right, hi) - math.Max(left, lo); overlap > bestOverlap {
			best, bestOverlap = i, overlap
		}
		lo = hi
	}
	if bestOverlap <= 0 {
		return columnIndex(boundaries, (left+right)/2)
	}
	return best
}

// columnIndex 返回左边界 x 落在第几列。
func columnIndex(boundaries []float64, x float64) int {
	idx := 0
	for _, b := range boundaries {
		if x > b {
			idx++
			continue
		}
		break
	}
	return idx
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
