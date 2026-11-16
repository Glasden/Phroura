package locales

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// docs/DESIGN.md §12 level 1 ④: interface text comes from the catalogs.
// This finds the text code writes in place: string literals with letters
// given where mygo takes text, directly, in a []string literal, joined
// with +, or through fmt.Sprintf, fmt.Sprint and ui.Textf. It is a
// syntactic scan: text passed through a variable or a constant is not
// followed.

const (
	mygoModule = "github.com/egoist/mygo"
	mygoUIPath = mygoModule + "/ui"
	widgetPath = "phroura/internal/ui/widget"
	widgetDir  = "internal/ui/widget"
)

// A textArgs says which arguments of a function are interface text: the
// indices in at, every argument from index from on (0 is none), and the
// fmt format at index format (0 is none), whose verbs are not text.
type textArgs struct {
	at     []int
	from   int
	format int
}

// textFuncs are the functions of mygo's ui package that take interface
// text. TestTextTablesMatchMygo checks every index against the locked
// version: ids, URLs and values are not text.
var textFuncs = map[string]textArgs{
	"Text":              {at: []int{1}},
	"Textf":             {format: 1},
	"Button":            {at: []int{1}},
	"PrimaryButton":     {at: []int{1}},
	"Link":              {at: []int{1}},
	"Badge":             {at: []int{1}},
	"Checkbox":          {at: []int{2}},
	"CheckboxGroup":     {at: []int{1}},
	"Toggle":            {at: []int{2}},
	"Radio":             {at: []int{3}},
	"Field":             {at: []int{1}},
	"Fieldset":          {at: []int{1}},
	"MenuButton":        {at: []int{1}},
	"PopoverMenuButton": {at: []int{1}},
	"SidebarSection":    {at: []int{1}},
	"SidebarItem":       {at: []int{3}},
	"TreeItem":          {at: []int{1}},
	"Collapsible":       {at: []int{1}},
	"AccordionItem":     {at: []int{1}},
	"Select":            {at: []int{2}},
	"Combobox":          {at: []int{2}},
	"Breadcrumbs":       {at: []int{1}},
	"Autocomplete":      {at: []int{2}},
	"TokenField":        {at: []int{2}},
	"AlertDialog":       {from: 2},
	"Tabs":              {from: 2},
	"Segmented":         {from: 2},
}

// textMethods take interface text at the given argument indices, whatever
// their receiver: an element's tooltip, placeholder, accessible label and
// description and validation error, menu items, announcements, toasts and
// window titles.
var textMethods = map[string][]int{
	"Tooltip":     {0},
	"Placeholder": {0},
	"Label":       {0},
	"Description": {0},
	"Error":       {0},
	"Item":        {0},
	"Submenu":     {0},
	"Announce":    {0},
	"Toast":       {0},
	"ToastAction": {0, 1},
	"SetTitle":    {0},
}

// textFields are the fields of mygo's structs that hold interface text:
// toasts, rich text spans, menu items, tray icons, notifications and
// dialogs. typeFields are fields that are text in one type only.
var (
	textFields = map[string]bool{
		"Title": true, "Subtitle": true, "Body": true, "Message": true, "Detail": true,
		"Label": true, "Description": true, "Action": true, "Text": true, "ToolTip": true,
		"Buttons": true, "CheckboxLabel": true, "ButtonLabel": true,
		"NameFieldLabel": true,
	}
	typeFields = map[string]map[string]bool{
		"FileFilter": {"Name": true},
	}
)

// widgetFuncs and widgetFields are the same for Phroura's components
// (internal/ui/widget), through which the interface reaches most of
// mygo's text. TestTextTablesMatchWidget checks them against the widget
// package.
var (
	widgetFuncs = map[string]textArgs{
		"Button":     {at: []int{2}},
		"IconButton": {at: []int{2}},
		"Switch":     {at: []int{2}},
		"Checkbox":   {at: []int{2}},
		"Segmented":  {at: []int{2}},
		"Locked":     {at: []int{1}},
		"Dialog":     {at: []int{2}},
		"DialogText": {at: []int{1}},
	}
	widgetFields = map[string]map[string]bool{
		"MenuItem":   {"Label": true},
		"Tab":        {"Title": true},
		"Option":     {"Label": true},
		"FontChoice": {"Label": true},
		"Confirm":    {"Title": true, "Body": true, "Action": true},
		// A session's name and title are data, the title the user's or
		// the agent conversation's; its status, when not the agent's,
		// comes from the catalogs.
		"Session": {"Status": true},
	}
)

// notTranslated are the names §10 rule 7 keeps as they are; a literal
// that is exactly one of them is fine.
var notTranslated = map[string]bool{
	"Phroura": true, "tmux": true, "SSH": true, "SFTP": true, "Claude Code": true, "Codex": true,
}

// formatVerb matches a fmt verb with its flags, width, precision and
// argument indices; its letters are not text.
var formatVerb = regexp.MustCompile(`%[-+# 0]*(\[\d+\])?(\*|\d+)?(\.(\[\d+\])?(\*|\d+)?)?(\[\d+\])?[a-zA-Z%]`)

type textViolation struct {
	line int
	text string
}

// textScan holds what a file calls the packages the scan cares about.
type textScan struct {
	fset      *token.FileSet
	ui        map[string]bool // names of mygo's ui package; "." for a dot import
	mygo      map[string]bool // names of any mygo package
	widget    map[string]bool // names of Phroura's widget package
	fmt       map[string]bool
	otherPkgs map[string]bool // names of other imported packages
	out       []textViolation
}

// hardcodedText returns the hard-coded interface text of one file.
func hardcodedText(fset *token.FileSet, f *ast.File) []textViolation {
	s := &textScan{fset: fset, ui: map[string]bool{}, mygo: map[string]bool{}, widget: map[string]bool{}, fmt: map[string]bool{}, otherPkgs: map[string]bool{}}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch {
		case p == mygoUIPath:
			s.ui[name] = true
			s.mygo[name] = true
		case p == mygoModule || strings.HasPrefix(p, mygoModule+"/"):
			s.mygo[name] = true
		case p == widgetPath:
			s.widget[name] = true
		case p == "fmt":
			s.fmt[name] = true
		default:
			s.otherPkgs[name] = true
		}
	}
	if len(s.mygo) == 0 && len(s.widget) == 0 {
		return nil
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			s.call(n)
		case *ast.CompositeLit:
			// Literals with an elided type are checked from the literal
			// that gives it.
			if n.Type != nil {
				s.lit(n, n.Type)
			}
		}
		return true
	})
	return s.out
}

func (s *textScan) call(n *ast.CallExpr) {
	fun := n.Fun
	switch f := fun.(type) {
	case *ast.IndexExpr: // a generic function instantiated explicitly
		fun = f.X
	case *ast.IndexListExpr:
		fun = f.X
	}
	var uiFunc string
	switch f := fun.(type) {
	case *ast.Ident:
		if s.ui["."] {
			uiFunc = f.Name
		}
	case *ast.SelectorExpr:
		pkg, isIdent := f.X.(*ast.Ident)
		if isIdent && s.ui[pkg.Name] {
			uiFunc = f.Sel.Name
			break
		}
		if isIdent && s.widget[pkg.Name] {
			if spec, ok := widgetFuncs[f.Sel.Name]; ok {
				s.args(n, spec)
			}
			return
		}
		idx, ok := textMethods[f.Sel.Name]
		if !ok || isIdent && (s.otherPkgs[pkg.Name] || s.fmt[pkg.Name]) {
			return
		}
		// A logger's Error takes a log message, not interface text.
		if f.Sel.Name == "Error" && strings.Contains(strings.ToLower(receiverName(f.X)), "log") {
			return
		}
		for _, i := range idx {
			if i < len(n.Args) {
				s.check(n.Args[i], false)
			}
		}
		return
	}
	if spec, ok := textFuncs[uiFunc]; ok {
		s.args(n, spec)
	}
}

// args checks the text arguments of a call.
func (s *textScan) args(n *ast.CallExpr, spec textArgs) {
	for i, arg := range n.Args {
		switch {
		case spec.format > 0 && i == spec.format:
			s.check(arg, true)
		case spec.format > 0 && i > spec.format, spec.from > 0 && i >= spec.from, slices.Contains(spec.at, i):
			s.check(arg, false)
		}
	}
}

// receiverName returns the last name of a receiver expression: logger in
// logger.Error, log in s.log.Error.
func receiverName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		return receiverName(e.Fun)
	}
	return ""
}

// lit checks a composite literal of type typ: the text fields of mygo's
// structs, and, for slices, arrays and maps, the elements whose type is
// elided.
func (s *textScan) lit(n *ast.CompositeLit, typ ast.Expr) {
	for {
		switch t := typ.(type) {
		case *ast.ParenExpr:
			typ = t.X
			continue
		case *ast.StarExpr:
			typ = t.X
			continue
		case *ast.IndexExpr: // a generic type, as widget.Option[int]
			typ = t.X
			continue
		case *ast.IndexListExpr:
			typ = t.X
			continue
		}
		break
	}
	elided := func(e ast.Expr, typ ast.Expr) {
		if c, ok := e.(*ast.CompositeLit); ok && c.Type == nil {
			s.lit(c, typ)
		}
	}
	switch t := typ.(type) {
	case *ast.SelectorExpr:
		pkg, ok := t.X.(*ast.Ident)
		if !ok {
			return
		}
		var isText func(field string) bool
		switch {
		case s.mygo[pkg.Name]:
			isText = func(field string) bool { return textFields[field] || typeFields[t.Sel.Name][field] }
		case s.widget[pkg.Name]:
			isText = func(field string) bool { return widgetFields[t.Sel.Name][field] }
		default:
			return
		}
		for _, elt := range n.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); ok && isText(key.Name) {
				s.check(kv.Value, false)
			}
		}
	case *ast.ArrayType:
		for _, elt := range n.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			elided(elt, t.Elt)
		}
	case *ast.MapType:
		for _, elt := range n.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elided(kv.Key, t.Key)
				elided(kv.Value, t.Value)
			}
		}
	}
}

// check reports the text e writes in place: a string literal with a
// letter, one in a []string literal or a +, or one given to fmt.Sprintf
// or fmt.Sprint. In a format, the verbs' letters are not text.
func (s *textScan) check(e ast.Expr, format bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return
		}
		text, err := strconv.Unquote(e.Value)
		if err != nil || notTranslated[text] {
			return
		}
		letters := text
		if format {
			letters = formatVerb.ReplaceAllString(text, "")
		}
		if strings.ContainsFunc(letters, unicode.IsLetter) {
			s.out = append(s.out, textViolation{s.fset.Position(e.Pos()).Line, text})
		}
	case *ast.ParenExpr:
		s.check(e.X, format)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			s.check(e.X, format)
			s.check(e.Y, format)
		}
	case *ast.CompositeLit:
		if at, ok := e.Type.(*ast.ArrayType); ok {
			if id, ok := at.Elt.(*ast.Ident); ok && id.Name == "string" {
				for _, elt := range e.Elts {
					s.check(elt, false)
				}
			}
		}
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		if !ok {
			return
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || !s.fmt[pkg.Name] {
			return
		}
		switch sel.Sel.Name {
		case "Sprintf":
			for i, arg := range e.Args {
				s.check(arg, i == 0)
			}
		case "Sprint", "Sprintln":
			for _, arg := range e.Args {
				s.check(arg, false)
			}
		}
	}
}

// skipTextDir reports whether a directory, relative to the module root,
// is outside the scan: spikes (not held to product standards), build
// output and directories Go ignores.
func skipTextDir(rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, prefix := range []string{"spikes", "dist"} {
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return true
		}
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "testdata" || part == "vendor" || part == "node_modules" ||
			(len(part) > 1 && (part[0] == '.' || part[0] == '_')) {
			return true
		}
	}
	return false
}

func TestNoHardcodedText(t *testing.T) {
	root := moduleRoot(t)
	var files int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel != "." && skipTextDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			return nil
		}
		files++
		for _, v := range hardcodedText(fset, f) {
			t.Errorf("%s:%d: interface text %q written in place; add it to internal/ui/locales (docs/DESIGN.md §10)", filepath.ToSlash(rel), v.line, v.text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("scanned no Go files")
	}
}

// checkFixture runs the scan over src and compares the lines it reports
// with the lines marked "// want".
func checkFixture(t *testing.T, src string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(src, "\n")
	want := map[int]bool{}
	for i, l := range lines {
		if strings.Contains(l, "// want") {
			want[i+1] = true
		}
	}
	got := map[int]bool{}
	for _, v := range hardcodedText(fset, f) {
		got[v.line] = true
		if !want[v.line] {
			t.Errorf("line %d: %q reported, but it is not interface text: %s", v.line, v.text, strings.TrimSpace(lines[v.line-1]))
		}
	}
	for line := range want {
		if !got[line] {
			t.Errorf("line %d not reported: %s", line, strings.TrimSpace(lines[line-1]))
		}
	}
}

// The scan must find what it is for, and leave alone what is not text.
func TestHardcodedTextFinds(t *testing.T) {
	checkFixture(t, `package p

import (
	"fmt"
	"log/slog"

	"github.com/egoist/mygo"
	gui "github.com/egoist/mygo/ui"
)

func view(c *gui.Context, w *mygo.Window, tx T, n int, name string, field gui.Element, logger *slog.Logger) {
	gui.Text(c, "Connecting…") // want
	gui.Button(c, tx.Retry())
	gui.Text(c, "Session "+name) // want
	gui.Text(c, (name + " ports")) // want
	gui.Text(c, fmt.Sprintf("%d sessions", n)) // want
	gui.Text(c, fmt.Sprintf("%s", "Connecting")) // want
	gui.Text(c, fmt.Sprint(n, " sessions")) // want
	gui.Text(c, fmt.Sprintf("%d", n))
	gui.Text(c, fmt.Sprintf("%[1]*.2f%%", n))
	gui.Text(c, fmt.Sprintf("%.[2]*f", n, n))
	gui.Text(c, fmt.Sprintf("%s: %v", name, n))
	gui.Textf(c, "%d ports open", n) // want
	gui.Textf(c, "%d/%d", n, n)
	gui.Text(c, "—")
	gui.Text(c, "tmux")
	gui.SidebarItem(c, "session-id", nil, "Sessions") // want
	gui.Segmented(c, nil, tx.A(), "Light") // want
	gui.AlertDialog(c, nil, tx.Title(), tx.Body(), "OK") // want
	gui.Radio[string](c, nil, "value", "Choice") // want
	gui.Radio(c, nil, "value", tx.Choice())
	gui.Fieldset(c, "Legend", nil) // want
	gui.Select(c, nil, []string{"Light", "Dark"}) // want
	gui.Select(c, nil, fonts)
	gui.Link(c, tx.Docs(), "https://example.com/docs")
	gui.Text(c, name).Tooltip("Copy path") // want
	field.Error("Invalid host") // want
	c.Toast("Saved") // want
	c.ToastAction(tx.Deleted(), "Undo", nil) // want
	w.SetTitle("Phroura")
	w.SetTitle("Settings") // want
	logger.Error("dial failed", "err", err)
	slog.Error("dial failed")
	_ = fmt.Errorf("dial failed")
	gui.Hex("#3f3f46")
	c.Key("drawer")
	_ = mygo.WindowOptions{Title: "Phroura", StateKey: "main"}
	_ = mygo.NotificationOptions{Title: "Session waiting"} // want
	_ = gui.Toast{Title: tx.Saved(), Description: "Copy failed"} // want
	_ = gui.Toast{Title: tx.Saved(), Type: "error"}
	_ = gui.Span{Text: "Rich", Font: "monospace"} // want
	_ = []*mygo.MenuItem{
		{Label: "Copy"}, // want
		{ID: "paste", Label: tx.Paste(), Submenu: []*mygo.MenuItem{
			{Label: "More"}, // want
		}},
	}
	_ = map[string]gui.Toast{"x": {Title: "Done"}} // want
	_ = mygo.MessageOptions{Buttons: []string{"OK"}} // want
	_ = mygo.FileFilter{Name: "Images", Extensions: []string{"png"}} // want
	_ = mygo.OpenDialogOptions{DefaultPath: "/home/u", Title: tx.Open()}
	_ = local{Title: "not mygo's"}
}
`)
}

func TestHardcodedTextDotImport(t *testing.T) {
	checkFixture(t, `package p

import . "github.com/egoist/mygo/ui"

func view(c *Context, tx T) {
	Text(c, "Hello") // want
	Button(c, tx.Retry())
	Radio[int](c, nil, 1, "One") // want
}
`)
}

// Phroura's components take text too, in a file that imports mygo or not.
func TestHardcodedTextWidget(t *testing.T) {
	checkFixture(t, `package p

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/widget"
)

func view(c *ui.Context, tx T, sel *int, on *bool, labels []string) {
	widget.Button(c, widget.Primary, "Allow") // want
	widget.Button(c, widget.Primary, tx.Allow())
	widget.IconButton(c, icons.X, "Close") // want
	widget.Switch(c, on, "Wrap lines") // want
	widget.Segmented(c, sel, []string{"Session", "Global"}) // want
	widget.Segmented(c, sel, labels)
	widget.Button(c, widget.Ghost, tx.More()).Tooltip("More") // want
	widget.Select(c, sel, opts).Label("Duration") // want
	widget.Menu(c, anchor, open, items)
	widget.Frame(c, settings, nil)
	_ = []widget.MenuItem{
		{Label: "Rename", Shortcut: "F2"}, // want
		{Label: tx.Close(), Danger: true},
	}
	_ = widget.Tab{Title: "Preview"} // want
	_ = widget.Tab{Title: name, Pinned: true}
	_ = []widget.Option[int]{{Value: 60, Label: "1 hour"}} // want
	_ = widget.Option[int]{Value: 60, Label: "1 hour"} // want
	_ = widget.Panes{Left: 240}
}
`)
	checkFixture(t, `package p

import w "phroura/internal/ui/widget"

func row(c *Context) {
	w.Button(c, w.Ghost, "Retry") // want
	w.Button(c, w.Ghost, "—")
}
`)
}

// widgetTables are the same check as TestTextTablesMatchMygo for the
// widget tables, against the widget package's source.
func TestTextTablesMatchWidget(t *testing.T) {
	names, err := filepath.Glob(filepath.Join(moduleRoot(t), widgetDir, "*.go"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no Go files in %s: %v", widgetDir, err)
	}
	funcs := map[string]*ast.FuncDecl{}
	structs := map[string]*ast.StructType{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					funcs[d.Name.Name] = d
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						if st, ok := ts.Type.(*ast.StructType); ok && ts.Name.IsExported() {
							structs[ts.Name.Name] = st
						}
					}
				}
			}
		}
	}
	for name, spec := range widgetFuncs {
		fd := funcs[name]
		if fd == nil {
			t.Errorf("widget.%s: no such function", name)
			continue
		}
		ps := params(fd)
		for _, i := range spec.at {
			if i >= len(ps) || !isTextType(ps[i]) {
				t.Errorf("widget.%s: parameter %d is not a string", name, i)
			}
		}
	}
	for typ, fields := range widgetFields {
		st := structs[typ]
		if st == nil {
			t.Errorf("widget.%s: no such struct", typ)
			continue
		}
		for name := range fields {
			found := false
			for _, f := range st.Fields.List {
				for _, n := range f.Names {
					found = found || n.Name == name && isTextType(f.Type)
				}
			}
			if !found {
				t.Errorf("widget.%s has no string field %s", typ, name)
			}
		}
	}
}

// mygoSource parses the locked version of mygo's ui and root packages.
type mygoSource struct {
	funcs   map[string][]*ast.FuncDecl // functions of package ui
	methods map[string][]*ast.FuncDecl // methods of both packages
	structs map[string]*ast.StructType // struct types of both packages
}

func loadMygoSource(t *testing.T) *mygoSource {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	cmd := exec.Command(goBin, "list", "-m", "-f", "{{.Dir}}", mygoModule)
	cmd.Dir = moduleRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -m %s: %v", mygoModule, err)
	}
	dir := strings.TrimSpace(string(out))
	src := &mygoSource{funcs: map[string][]*ast.FuncDecl{}, methods: map[string][]*ast.FuncDecl{}, structs: map[string]*ast.StructType{}}
	for _, pkg := range []string{"ui", "."} {
		names, err := filepath.Glob(filepath.Join(dir, pkg, "*.go"))
		if err != nil || len(names) == 0 {
			t.Fatalf("no Go files in %s/%s: %v", dir, pkg, err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Recv != nil {
						src.methods[d.Name.Name] = append(src.methods[d.Name.Name], d)
					} else if pkg == "ui" {
						src.funcs[d.Name.Name] = append(src.funcs[d.Name.Name], d)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						if ts, ok := spec.(*ast.TypeSpec); ok {
							if st, ok := ts.Type.(*ast.StructType); ok && ts.Name.IsExported() {
								src.structs[ts.Name.Name] = st
							}
						}
					}
				}
			}
		}
	}
	return src
}

// params returns the types of a function's parameters, one per argument.
func params(fd *ast.FuncDecl) []ast.Expr {
	var out []ast.Expr
	for _, field := range fd.Type.Params.List {
		n := max(len(field.Names), 1)
		for range n {
			out = append(out, field.Type)
		}
	}
	return out
}

// isTextType reports whether a parameter or field type can carry text:
// string, []string or ...string.
func isTextType(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name == "string"
	case *ast.ArrayType:
		return isTextType(e.Elt) && e.Len == nil
	case *ast.Ellipsis:
		return isTextType(e.Elt)
	}
	return false
}

// The tables name real mygo functions, methods and fields, and every
// index they give is a text parameter, so that a mygo upgrade that moves
// an argument fails here rather than letting text through.
func TestTextTablesMatchMygo(t *testing.T) {
	src := loadMygoSource(t)
	for name, spec := range textFuncs {
		decls := src.funcs[name]
		if len(decls) != 1 {
			t.Errorf("ui.%s: %d declarations in mygo, want 1", name, len(decls))
			continue
		}
		ps := params(decls[0])
		idx := slices.Clone(spec.at)
		if spec.format > 0 {
			idx = append(idx, spec.format)
		}
		if spec.from > 0 {
			if spec.from >= len(ps) {
				t.Errorf("ui.%s: from %d, but it has %d parameters", name, spec.from, len(ps))
			}
			for i := spec.from; i < len(ps); i++ {
				idx = append(idx, i)
			}
		}
		for _, i := range idx {
			if i >= len(ps) || !isTextType(ps[i]) {
				t.Errorf("ui.%s: parameter %d is not a string", name, i)
			}
		}
	}
	for name, idx := range textMethods {
		ok := slices.ContainsFunc(src.methods[name], func(fd *ast.FuncDecl) bool {
			ps := params(fd)
			for _, i := range idx {
				if i >= len(ps) || !isTextType(ps[i]) {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Errorf("no mygo method %s with string parameters at %v", name, idx)
		}
	}
	hasField := func(st *ast.StructType, name string) bool {
		for _, f := range st.Fields.List {
			for _, n := range f.Names {
				if n.Name == name && isTextType(f.Type) {
					return true
				}
			}
		}
		return false
	}
	for name := range textFields {
		found := false
		for _, st := range src.structs {
			if hasField(st, name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no mygo struct has a string field %s", name)
		}
	}
	for typ, fields := range typeFields {
		st := src.structs[typ]
		for name := range fields {
			if st == nil || !hasField(st, name) {
				t.Errorf("mygo's %s has no string field %s", typ, name)
			}
		}
	}
}
