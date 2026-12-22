package platform

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var safeName = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func (a *App) reportsList(w http.ResponseWriter, r *http.Request) {
	d := a.Store.Snapshot()
	slices.Reverse(d.Reports)
	send(w, 200, d.Reports)
}
func (a *App) reportsCreate(w http.ResponseWriter, r *http.Request) {
	var v struct {
		ExecutionID int64  `json:"executionId"`
		Name        string `json:"name"`
		Format      string `json:"format"`
	}
	if err := decodeJSON(r, &v); err != nil {
		fail(w, 400, err.Error())
		return
	}
	if v.Name == "" {
		v.Name = "Test execution report"
	}
	if len(v.Name) > 100 || !slices.Contains([]string{"html", "pdf", "xlsx"}, v.Format) {
		fail(w, 400, "报告名称或格式无效")
		return
	}
	snap := a.Store.Snapshot()
	var run *Execution
	for _, e := range snap.Executions {
		if e.ID == v.ExecutionID {
			x := e
			run = &x
			break
		}
	}
	if run == nil {
		fail(w, 404, "执行记录不存在")
		return
	}
	if run.Status == "running" {
		fail(w, 409, "执行尚未完成")
		return
	}
	logs := []Log{}
	for _, l := range snap.Logs {
		if l.ExecutionID == run.ID {
			logs = append(logs, l)
		}
	}
	var content []byte
	var err error
	switch v.Format {
	case "html":
		content = generateHTML(*run, logs, v.Name)
	case "xlsx":
		content, err = generateXLSX([][]string{{"Time", "Level", "Message"}}, logsToRows(logs))
	case "pdf":
		content = generatePDF(*run, logs, v.Name)
	}
	if err != nil {
		fail(w, 500, "报告生成失败: "+err.Error())
		return
	}
	if err := os.MkdirAll(a.ReportsDir, 0700); err != nil {
		fail(w, 500, "无法创建报告目录")
		return
	}
	var report Report
	err = a.Store.Update(func(d *Data) error {
		report = Report{ID: d.ID(), ExecutionID: run.ID, Name: v.Name, Format: v.Format, CreatedAt: now(), Bytes: int64(len(content))}
		report.FileName = fmt.Sprintf("report-%d-%s.%s", report.ID, safeName.ReplaceAllString(v.Name, "-"), v.Format)
		return nil
	})
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	full := filepath.Join(a.ReportsDir, report.FileName)
	if err := os.WriteFile(full, content, 0600); err != nil {
		fail(w, 500, "保存报告文件失败")
		return
	}
	err = a.Store.Update(func(d *Data) error { d.Reports = append(d.Reports, report); return nil })
	if err != nil {
		_ = os.Remove(full)
		fail(w, 500, "保存报告记录失败")
		return
	}
	send(w, 201, report)
}
func (a *App) reportFile(r *http.Request) (Report, string, error) {
	id, err := idParam(r)
	if err != nil {
		return Report{}, "", err
	}
	for _, x := range a.Store.Snapshot().Reports {
		if x.ID == id {
			file := filepath.Join(a.ReportsDir, x.FileName)
			if filepath.Base(file) != x.FileName {
				return Report{}, "", errors.New("invalid report path")
			}
			if _, err := os.Stat(file); err != nil {
				return Report{}, "", err
			}
			return x, file, nil
		}
	}
	return Report{}, "", os.ErrNotExist
}
func (a *App) reportDownload(w http.ResponseWriter, r *http.Request) {
	rp, file, err := a.reportFile(r)
	if err != nil {
		fail(w, 404, "报告文件不存在")
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, rp.FileName))
	http.ServeFile(w, r, file)
}
func (a *App) reportPreview(w http.ResponseWriter, r *http.Request) {
	rp, file, err := a.reportFile(r)
	if err != nil {
		fail(w, 404, "报告文件不存在")
		return
	}
	if rp.Format != "html" {
		fail(w, 400, "仅 HTML 报告支持预览")
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	http.ServeFile(w, r, file)
}
func logsToRows(logs []Log) [][]string {
	out := make([][]string, 0, len(logs))
	for _, l := range logs {
		out = append(out, []string{l.Time.Format(time.RFC3339), l.Level, l.Message})
	}
	return out
}
func generateHTML(run Execution, logs []Log, name string) []byte {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>TestPilot Report</title><style>body{font:15px system-ui;max-width:1020px;margin:48px auto;padding:0 28px;color:#1d2440;background:#f7f8fc}header{background:#172b4d;color:white;padding:30px;border-radius:20px}h1{margin:0 0 8px;font-size:27px}.stats{display:flex;gap:16px;margin:25px 0}.stats div{background:white;flex:1;border:1px solid #e7eaf3;border-radius:14px;padding:18px}.stats strong{font-size:28px}table{width:100%;border-collapse:collapse;background:white;border-radius:14px;overflow:hidden}th,td{text-align:left;padding:13px;border-bottom:1px solid #edf0f5}th{background:#eef2fb}span{font-size:13px;color:#bac7e0}</style>`)
	fmt.Fprintf(&b, "<header><h1>%s</h1><span>TestPilot · #%d · %s</span></header>", html.EscapeString(name), run.ID, run.StartedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "<div class=stats><div>Task<br><strong>%s</strong></div><div>Passed<br><strong>%d</strong></div><div>Failed<br><strong>%d</strong></div><div>Status<br><strong>%s</strong></div></div>", html.EscapeString(run.TaskName), run.Passed, run.Failed, html.EscapeString(run.Status))
	b.WriteString("<h2>Execution logs</h2><table><thead><tr><th>Time</th><th>Level</th><th>Message</th></tr></thead><tbody>")
	for _, l := range logs {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td></tr>", html.EscapeString(l.Time.Format("15:04:05")), html.EscapeString(l.Level), html.EscapeString(l.Message))
	}
	b.WriteString("</tbody></table></html>")
	return []byte(b.String())
}

// Built-in PDF generator prints a summary in ASCII to remain portable without
// bundling fonts. HTML and XLSX retain full Unicode log content.
func generatePDF(run Execution, logs []Log, name string) []byte {
	esc := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if r < 32 || r > 126 {
				b.WriteByte('?')
			} else if r == '(' || r == ')' || r == '\\' {
				b.WriteByte('\\')
				b.WriteRune(r)
			} else {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	lines := []string{"TestPilot - Execution Report", fmt.Sprintf("Run #%d | Task: %s", run.ID, esc(run.TaskName)), fmt.Sprintf("Status: %s | Passed: %d | Failed: %d", run.Status, run.Passed, run.Failed), fmt.Sprintf("Start: %s", run.StartedAt.Format(time.RFC3339)), "----------------------------------------"}
	for _, l := range logs {
		lines = append(lines, esc(l.Time.Format("15:04:05")+" ["+l.Level+"] "+l.Message))
	}
	// Each page uses 48 short lines; create one font and one stream per page.
	objects := []string{"", ""}
	catalogIndex := 1
	pagesIndex := 2
	add := func(obj string) int { objects = append(objects, obj); return len(objects) }
	fontIndex := add("<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>")
	kids := []string{}
	for start := 0; start < len(lines); start += 48 {
		end := start + 48
		if end > len(lines) {
			end = len(lines)
		}
		var content strings.Builder
		content.WriteString("BT /F1 10 Tf 40 800 Td 13 TL\n")
		for _, l := range lines[start:end] {
			if len(l) > 100 {
				l = l[:100]
			}
			fmt.Fprintf(&content, "(%s) Tj T*\n", l)
		}
		content.WriteString("ET")
		stream := content.String()
		streamIdx := add(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
		pageIdx := add(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", fontIndex, streamIdx))
		kids = append(kids, fmt.Sprintf("%d 0 R", pageIdx))
	}
	objects[catalogIndex-1] = "<< /Type /Catalog /Pages 2 0 R >>"
	objects[pagesIndex-1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%TestPilot\n")
	offsets := []int{0}
	for i, obj := range objects {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}
func excelCell(value string) string {
	return `<c t="inlineStr"><is><t>` + xmlEscape(value) + `</t></is></c>`
}
func xmlEscape(v string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}
func generateXLSX(headers, records [][]string) ([]byte, error) {
	rows := append(append([][]string{}, headers...), records...)
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		for _, v := range row {
			sheet.WriteString(excelCell(v))
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	files := map[string]string{"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`, "_rels/.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`, "xl/workbook.xml": `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="TestPilot" sheetId="1" r:id="rId1"/></sheets></workbook>`, "xl/_rels/workbook.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`, "xl/worksheets/sheet1.xml": sheet.String()}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/worksheets/sheet1.xml"} {
		f, err := zw.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err = f.Write([]byte(files[name])); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
func (a *App) casesExport(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format != "xlsx" && format != "csv" {
		fail(w, 400, "支持 csv 或 xlsx")
		return
	}
	cases := a.Store.Snapshot().Cases
	rows := [][]string{{"Name", "SuiteID", "Priority", "Type", "Method", "URL", "ExpectedStatus", "Contains", "Body", "Description", "Alias", "BearerRef"}}
	for _, c := range cases {
		rows = append(rows, []string{c.Name, strconv.FormatInt(c.SuiteID, 10), c.Priority, c.Type, c.Method, c.URL, strconv.Itoa(c.ExpectedStatus), c.ExpectContains, c.Body, c.Description, c.Alias, c.BearerRef})
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="testpilot-cases.%s"`, format))
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
		_ = csv.NewWriter(w).WriteAll(rows)
		return
	}
	b, err := generateXLSX(rows[:1], rows[1:])
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	_, _ = w.Write(b)
}
func (a *App) casesImport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		fail(w, 400, "上传文件太大或格式错误")
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		fail(w, 400, "缺少 file 字段")
		return
	}
	defer f.Close()
	var rows [][]string
	lower := strings.ToLower(header.Filename)
	if strings.HasSuffix(lower, ".csv") {
		rows, err = csv.NewReader(io.LimitReader(f, 10<<20)).ReadAll()
	} else if strings.HasSuffix(lower, ".xlsx") {
		b, e := io.ReadAll(io.LimitReader(f, 10<<20))
		if e != nil {
			err = e
		} else {
			rows, err = readXLSX(b)
		}
	} else {
		fail(w, 400, "只支持 .csv / .xlsx")
		return
	}
	if err != nil {
		fail(w, 400, "解析文件失败: "+err.Error())
		return
	}
	if len(rows) < 2 || len(rows) > 2001 {
		fail(w, 400, "用例数量需为 1–2000")
		return
	}
	cases := []Case{}
	for i, row := range rows[1:] {
		if len(row) < 7 {
			fail(w, 400, fmt.Sprintf("第 %d 行列数不足", i+2))
			return
		}
		suiteID, err := strconv.ParseInt(strings.TrimSpace(row[1]), 10, 64)
		if err != nil {
			fail(w, 400, fmt.Sprintf("第 %d 行 SuiteID 无效", i+2))
			return
		}
		status, err := strconv.Atoi(strings.TrimSpace(row[6]))
		if err != nil {
			fail(w, 400, fmt.Sprintf("第 %d 行状态码无效", i+2))
			return
		}
		c := Case{SuiteID: suiteID, Name: row[0], Priority: row[2], Type: row[3], Method: strings.ToUpper(row[4]), URL: row[5], ExpectedStatus: status}
		if len(row) > 7 {
			c.ExpectContains = row[7]
		}
		if len(row) > 8 {
			c.Body = row[8]
		}
		if len(row) > 9 {
			c.Description = row[9]
		}
		if len(row) > 10 {
			c.Alias = row[10]
		}
		if len(row) > 11 {
			c.BearerRef = row[11]
		}
		if err := validateCase(c); err != nil {
			fail(w, 400, fmt.Sprintf("第 %d 行: %s", i+2, err.Error()))
			return
		}
		cases = append(cases, c)
	}
	err = a.Store.Update(func(d *Data) error {
		for _, c := range cases {
			if !containsSuite(d, c.SuiteID) {
				return fmt.Errorf("用例集 %d 不存在", c.SuiteID)
			}
		}
		for i := range cases {
			cases[i].ID = d.ID()
			cases[i].CreatedAt = now()
			d.Cases = append(d.Cases, cases[i])
		}
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	send(w, 201, map[string]int{"imported": len(cases)})
}

// readXLSX accepts inline/shared string worksheets and caps expanded contents.
func readXLSX(data []byte) ([][]string, error) {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var shared []string
	var sheetData []byte
	for _, f := range r.File {
		if f.UncompressedSize64 > 10<<20 {
			continue
		}
		if f.Name != "xl/sharedStrings.xml" && f.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		rc, e := f.Open()
		if e != nil {
			return nil, e
		}
		b, e := io.ReadAll(io.LimitReader(rc, 10<<20))
		rc.Close()
		if e != nil {
			return nil, e
		}
		if f.Name == "xl/sharedStrings.xml" {
			var parsed struct {
				Items []struct {
					Text string `xml:"t"`
					Runs []struct {
						T string `xml:"t"`
					} `xml:"r"`
				} `xml:"si"`
			}
			if e = xml.Unmarshal(b, &parsed); e == nil {
				for _, item := range parsed.Items {
					v := item.Text
					for _, run := range item.Runs {
						v += run.T
					}
					shared = append(shared, v)
				}
			}
		} else {
			sheetData = b
		}
	}
	if len(sheetData) == 0 {
		return nil, errors.New("sheet1.xml 不存在")
	}
	var sheet struct {
		SheetData struct {
			Rows []struct {
				Cells []struct {
					Ref    string `xml:"r,attr"`
					Type   string `xml:"t,attr"`
					V      string `xml:"v"`
					Inline struct {
						T string `xml:"t"`
					} `xml:"is"`
				} `xml:"c"`
			} `xml:"row"`
		} `xml:"sheetData"`
	}
	if err := xml.Unmarshal(sheetData, &sheet); err != nil {
		return nil, err
	}
	rows := [][]string{}
	for _, row := range sheet.SheetData.Rows {
		record := make([]string, 10)
		pos := 0
		for _, cell := range row.Cells {
			if ref := cell.Ref; ref != "" {
				pos = excelColumnIndex(ref)
			}
			if pos < 0 || pos >= 10 {
				continue
			}
			value := cell.V
			if cell.Type == "inlineStr" {
				value = cell.Inline.T
			}
			if cell.Type == "s" {
				i, e := strconv.Atoi(value)
				if e == nil && i >= 0 && i < len(shared) {
					value = shared[i]
				}
			}
			record[pos] = value
			pos++
		}
		rows = append(rows, record)
		if len(rows) > 2001 {
			return nil, errors.New("最多导入 2000 条用例")
		}
	}
	return rows, nil
}
func excelColumnIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A') + 1
	}
	return n - 1
}
