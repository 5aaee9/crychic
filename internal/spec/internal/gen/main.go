// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command gen writes internal/spec's section tree from the spec sources the
// dev shell exports: MATRIX_SPEC, the release spec.Target names, and
// MATRIX_SPEC_MAIN, the main branch that adds the next release's sections.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// heading is a Markdown heading of a rendered spec page.
type heading struct {
	level   int
	title   string
	anchor  string
	addedIn string
	// module is the cs-module file the heading opens, if any.
	module string
	// names are the m.* identifiers the body names before the next heading,
	// including those of the API and event definitions it embeds.
	names []string
}

var (
	headingLine  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*(?:\{(?:#([\w-]+)|id="([\w-]+)")\})?\s*$`)
	csModule     = regexp.MustCompile(`^\{\{% cs-module name="[^"]*" filename="([\w-]+)" %\}\}`)
	addedIn      = regexp.MustCompile(`\{\{% added-in v="1\.(\d+)" %\}\}`)
	htmlTag      = regexp.MustCompile(`<[^>]*>`)
	frontTitle   = regexp.MustCompile(`(?m)^title:\s*"?(.*?)"?\s*$`)
	changelogVer = regexp.MustCompile(`^v1\.(\d+)\.md$`)
	wordSplit    = regexp.MustCompile(`[^A-Za-z0-9]+`)
	// specName matches an identifier in the spec's m. namespace that no
	// other identifier character precedes.
	specName  = regexp.MustCompile(`(?:^|[^\w.$-])(m\.[a-z0-9_]+(?:[.-][a-z0-9_]+)*)`)
	shortcode = regexp.MustCompile(`\{\{% (event-group|event-fields|event|msgtypes|http-api|definition|rver-fragment)(\s[^%]*)?%\}\}`)
	scArg     = regexp.MustCompile(`(\w+)="([^"]*)"`)
	yamlRef   = regexp.MustCompile(`\$ref:\s*['"]?([^'"\s#]+)`)
	codeSpan  = regexp.MustCompile("`([^`\n]{1,100})`")
	codeWord  = regexp.MustCompile(`^[A-Za-z0-9_./{}#:$@!-]{2,}$`)
	errorCode = regexp.MustCompile(`\bM_[A-Z0-9_]+\b`)
	basePath  = regexp.MustCompile(`basePath:\s*\n\s*default:\s*(\S+)`)
	apiPath   = regexp.MustCompile(`(?m)^  "?(/[^"\s]*)"?:\s*$`)
)

// termsIn lists the identifiers in text: m.* names, error codes, and the
// words of code spans, which is how the spec marks keys, values and paths.
func termsIn(text string) []string {
	out := namesIn(text)
	out = append(out, errorCode.FindAllString(text, -1)...)
	for _, m := range codeSpan.FindAllStringSubmatch(text, -1) {
		for _, w := range strings.Fields(m[1]) {
			if codeWord.MatchString(w) {
				out = append(out, strings.TrimPrefix(w, "/"))
			}
		}
	}
	return out
}

var yamlKey = regexp.MustCompile(`^( *)([A-Za-z0-9_.$-]+):`)

// propertyNames lists the property names a JSON schema in YAML defines: the
// keys directly under a properties key.
func propertyNames(schema string) []string {
	var out []string
	parent := -1
	for _, line := range strings.Split(schema, "\n") {
		m := yamlKey.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		indent := len(m[1])
		switch {
		case indent <= parent:
			parent = -1
		case parent >= 0 && indent == parent+2:
			out = append(out, m[2])
		}
		if m[2] == "properties" {
			parent = indent
		}
	}
	return out
}

// endpoints lists the paths an OpenAPI file defines, without the leading
// slash, such as _matrix/client/v3/keys/upload.
func endpoints(api string) []string {
	base := ""
	if m := basePath.FindStringSubmatch(api); m != nil {
		base = m[1]
	}
	var out []string
	for _, m := range apiPath.FindAllStringSubmatch(api, -1) {
		out = append(out, strings.TrimPrefix(base+m[1], "/"))
	}
	return out
}

// namesIn lists the m.* identifiers in text, where a data file named after
// one, such as m.room.member.yaml, stands for it.
func namesIn(text string) []string {
	var out []string
	for _, m := range specName.FindAllStringSubmatch(strings.ReplaceAll(text, "\\", ""), -1) {
		out = append(out, strings.TrimSuffix(strings.TrimSuffix(m[1], ".yaml"), ".json"))
	}
	return out
}

// fileNames lists the m.* identifiers of a data file and of the files its
// $refs name, once per file.
func (t *tree) fileNames(path string, seen map[string]bool) []string {
	if seen[path] {
		return nil
	}
	seen[path] = true
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("%v", err)
	}
	out := termsIn(string(data))
	if strings.HasSuffix(path, ".yaml") {
		out = append(out, propertyNames(string(data))...)
	}
	if strings.Contains(filepath.ToSlash(path), "/data/api/") {
		out = append(out, endpoints(string(data))...)
	}
	for _, m := range yamlRef.FindAllStringSubmatch(string(data), -1) {
		out = append(out, t.fileNames(filepath.Join(filepath.Dir(path), m[1]), seen)...)
	}
	return out
}

// shortcodeNames lists the identifiers of the definitions a line embeds.
func (t *tree) shortcodeNames(line string) []string {
	var out []string
	schema := filepath.Join(t.root, "data", "event-schemas", "schema")
	for _, m := range shortcode.FindAllStringSubmatch(line, -1) {
		args := map[string]string{}
		for _, a := range scArg.FindAllStringSubmatch(m[2], -1) {
			args[a[1]] = a[2]
		}
		var files []string
		switch m[1] {
		case "event":
			files = []string{filepath.Join(schema, args["event"]+".yaml")}
			out = append(out, namesIn(" "+args["event"])...)
		case "event-group":
			files, _ = filepath.Glob(filepath.Join(schema, args["group_name"]+"*.yaml"))
			out = append(out, namesIn(" "+args["group_name"])...)
		case "event-fields":
			files = []string{filepath.Join(schema, "core-event-schema", args["event_type"]+".yaml")}
		case "msgtypes":
			files, _ = filepath.Glob(filepath.Join(schema, "m.room.message$*.yaml"))
		case "http-api":
			files = []string{filepath.Join(t.root, "data", "api", args["spec"], args["api"]+".yaml")}
		case "definition":
			files = []string{filepath.Join(t.root, "data", args["path"]+".yaml")}
			out = append(out, namesIn(" "+filepath.Base(args["path"]))...)
		case "rver-fragment":
			files = []string{filepath.Join(t.root, "content", "rooms", "fragments", args["name"]+".md")}
		}
		for _, f := range files {
			out = append(out, t.fileNames(f, map[string]bool{})...)
		}
	}
	return out
}

// slug is Hugo's automatic heading ID.
func slug(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// readPage lists a page's headings in render order, expanding cs-module
// shortcodes with the module files in modules. The first entry, at level 0,
// holds the names of the text before the first heading.
func (t *tree) readPage(path, modules string) []heading {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	out := []heading{{}}
	fenced := false
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		last := &out[len(out)-1]
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			last.names = append(last.names, termsIn(line)...)
			continue
		}
		if m := csModule.FindStringSubmatch(line); m != nil && modules != "" {
			sub := t.readPage(filepath.Join(modules, m[1]+".md"), "")[1:]
			if len(sub) == 0 || sub[0].level != 3 {
				log.Fatalf("%s: module %s does not open with a level 3 heading", path, m[1])
			}
			sub[0].module = m[1]
			out = append(out, sub...)
			continue
		}
		m := headingLine.FindStringSubmatch(line)
		if m == nil {
			last.names = append(last.names, termsIn(shortcode.ReplaceAllString(line, ""))...)
			last.names = append(last.names, t.shortcodeNames(line)...)
			continue
		}
		h := heading{level: len(m[1]), title: strings.TrimSpace(htmlTag.ReplaceAllString(m[2], "")), anchor: m[3] + m[4]}
		// The spec marks a new section on the first line of its body.
		for _, next := range lines[i+1:] {
			if next = strings.TrimSpace(next); next != "" {
				if a := addedIn.FindStringSubmatch(next); a != nil && strings.HasPrefix(next, a[0]) {
					h.addedIn = "1." + a[1]
				}
				break
			}
		}
		out = append(out, h)
	}
	return out
}

// assignAnchors gives headings without an explicit ID Hugo's automatic one,
// suffixed like Hugo when the page already has it.
func assignAnchors(hs []heading) {
	seen := map[string]bool{}
	for _, h := range hs {
		if h.anchor != "" {
			seen[h.anchor] = true
		}
	}
	for i := range hs {
		if hs[i].anchor != "" || hs[i].level == 0 {
			continue
		}
		base := slug(hs[i].title)
		id := base
		for n := 1; seen[id]; n++ {
			id = base + "-" + strconv.Itoa(n)
		}
		seen[id] = true
		hs[i].anchor = id
	}
}

// genericTitles are module subsections every module may have; a change to
// one belongs to the module itself.
var genericTitles = []string{"client behaviour", "server behaviour", "events", "security considerations", "protocol definitions", "recommended client behaviour", "rationale"}

// skipped reports whether a document heading is about the document itself,
// or repeats an earlier room version, rather than a part of the protocol.
func skipped(title string) bool {
	return slices.Contains([]string{"IPR", "Feedback", "Acknowledgements", "License"}, title) || strings.HasPrefix(title, "Unchanged from")
}

// rootNames shortens the identifiers of sections whose titles make long ones.
var rootNames = map[string]string{
	"End-to-End Encryption":                        "E2EE",
	"Real-Time Communication (MatrixRTC)":          "MatrixRTC",
	"Voice over IP":                                "VoIP",
	"SSO client login/authentication":              "SSO",
	"Server Access Control Lists (ACLs) for rooms": "ServerACLs",
	"Capabilities negotiation":                     "Capabilities",
}

// section is one entry of the generated tree.
type section struct {
	ident, title, doc, anchor, parent string
	desktopRequired                   bool
	since                             string
	key                               string
}

func ident(prefix, title string) string {
	if name, ok := rootNames[title]; ok && prefix == "" {
		return name
	}
	var b strings.Builder
	b.WriteString(prefix)
	for _, w := range wordSplit.Split(strings.ReplaceAll(title, "'", ""), -1) {
		if w == "" {
			continue
		}
		b.WriteString(strings.ToUpper(w[:1]) + w[1:])
	}
	return b.String()
}

// tree is the sections of one spec checkout.
type tree struct {
	root     string
	sections []section
	// names holds each section's identifiers, by key.
	names map[string][]string
}

// note adds names to the section with key, unless key is empty: the text
// belongs to no section in the tree.
func (t *tree) note(key string, names []string) {
	if key != "" {
		t.names[key] = append(t.names[key], names...)
	}
}

func (t *tree) add(s section, parent *section) section {
	s.key = s.doc + "#" + s.title
	if parent != nil {
		s.parent = parent.ident
		s.key = parent.key + "/" + s.title
		s.desktopRequired = s.desktopRequired || parent.desktopRequired
	}
	t.sections = append(t.sections, s)
	return s
}

// docTree adds a document's level 2 and 3 headings under prefix.
func (t *tree) docTree(doc, prefix string, required bool, parent *section) {
	hs := t.readPage(filepath.Join(t.root, "content", doc+".md"), "")
	assignAnchors(hs)
	var top section
	cur := ""
	if parent != nil {
		cur = parent.key
	}
	for _, h := range hs {
		switch {
		case h.level == 2 && skipped(h.title):
			top, cur = section{}, ""
		case h.level == 2:
			top = t.add(section{ident: ident(prefix, h.title), title: h.title, doc: doc, anchor: h.anchor, desktopRequired: required, since: h.addedIn}, parent)
			cur = top.key
		case h.level == 3 && top.ident != "":
			cur = t.add(section{ident: ident(top.ident, h.title), title: h.title, doc: doc, anchor: h.anchor, since: h.addedIn}, &top).key
		}
		t.note(cur, h.names)
	}
}

var profileRow = regexp.MustCompile(`^\|\s*\[[^\]]*\]\(#([\w-]+)\)\s*\|[^|]*\|[^|]*\|\s*(\w+)\s*\|`)

func (t *tree) clientServer() {
	doc := "client-server-api"
	index := filepath.Join(t.root, "content", doc, "_index.md")
	desktop := map[string]bool{}
	data, err := os.ReadFile(index)
	if err != nil {
		log.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if m := profileRow.FindStringSubmatch(line); m != nil {
			desktop[m[1]] = m[2] == "Required"
		}
	}
	hs := t.readPage(index, filepath.Join(t.root, "content", doc, "modules"))
	assignAnchors(hs)
	var top, mod section
	inModules := false
	cur := ""
	for _, h := range hs {
		switch {
		case h.level == 2:
			inModules = h.title == "Modules"
			mod, cur = section{}, ""
			if !inModules {
				top = t.add(section{ident: ident("", h.title), title: h.title, doc: doc, anchor: h.anchor, desktopRequired: true, since: h.addedIn}, nil)
				cur = top.key
			}
		case h.level == 3 && !inModules:
			cur = t.add(section{ident: ident(top.ident, h.title), title: h.title, doc: doc, anchor: h.anchor, since: h.addedIn}, &top).key
		case h.level == 3 && h.module != "":
			required := desktop[h.anchor]
			delete(desktop, h.anchor)
			mod = t.add(section{ident: ident("", h.title), title: h.title, doc: doc, anchor: h.anchor, desktopRequired: required, since: h.addedIn}, nil)
			cur = mod.key
		case h.level == 3:
			mod, cur = section{}, ""
		case h.level == 4 && mod.ident != "" && !slices.Contains(genericTitles, strings.ToLower(h.title)):
			cur = t.add(section{ident: ident(mod.ident, h.title), title: h.title, doc: doc, anchor: h.anchor, since: h.addedIn}, &mod).key
		case h.level == 4 && mod.ident != "":
			cur = mod.key
		}
		t.note(cur, h.names)
	}
	for anchor := range desktop {
		log.Fatalf("feature profile row #%s names no module", anchor)
	}
}

func (t *tree) roomVersions() {
	dir := filepath.Join(t.root, "content", "rooms")
	root := t.add(section{ident: "RoomVersions", title: "Room Versions", doc: "rooms", desktopRequired: true}, nil)
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Fatal(err)
	}
	var versions []int
	for _, e := range entries {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(e.Name(), "v"), ".md")); err == nil && strings.HasPrefix(e.Name(), "v") {
			versions = append(versions, n)
		}
	}
	slices.Sort(versions)
	for _, n := range versions {
		doc := "rooms/v" + strconv.Itoa(n)
		data, err := os.ReadFile(filepath.Join(t.root, "content", doc+".md"))
		if err != nil {
			log.Fatal(err)
		}
		title := "Room Version " + strconv.Itoa(n)
		if m := frontTitle.FindSubmatch(data); m != nil {
			title = string(m[1])
		}
		v := t.add(section{ident: "RoomV" + strconv.Itoa(n), title: title, doc: doc}, &root)
		t.docTree(doc, v.ident, false, &v)
	}
}

func load(root string) *tree {
	t := &tree{root: root, names: map[string][]string{}}
	t.clientServer()
	t.docTree("server-server-api", "Federation", false, nil)
	t.docTree("appendices", "Appendix", true, nil)
	t.docTree("olm-megolm/olm", "Olm", true, nil)
	t.docTree("olm-megolm/megolm", "Megolm", true, nil)
	t.roomVersions()
	return t
}

// latestRelease is the newest release in a checkout's changelog, as 1.N.
func latestRelease(root string) int {
	entries, err := os.ReadDir(filepath.Join(root, "content", "changelog"))
	if err != nil {
		log.Fatal(err)
	}
	latest := 0
	for _, e := range entries {
		if m := changelogVer.FindStringSubmatch(e.Name()); m != nil {
			n, _ := strconv.Atoi(m[1])
			latest = max(latest, n)
		}
	}
	return latest
}

func minor(v string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(v, "1."))
	return n
}

func main() {
	targetRoot, mainRoot := os.Getenv("MATRIX_SPEC"), os.Getenv("MATRIX_SPEC_MAIN")
	if targetRoot == "" || mainRoot == "" {
		log.Fatal("MATRIX_SPEC and MATRIX_SPEC_MAIN are unset; run in the dev shell")
	}
	target := latestRelease(targetRoot)
	next := "1." + strconv.Itoa(target+1)
	targetTree := load(targetRoot)
	inTarget := map[string]bool{}
	for _, s := range targetTree.sections {
		inTarget[s.key] = true
	}
	main := load(mainRoot)
	since := map[string]string{}
	idents := map[string]bool{}
	for i := range main.sections {
		s := &main.sections[i]
		if idents[s.ident] {
			log.Fatalf("two sections are named %s; add a rootNames entry", s.ident)
		}
		idents[s.ident] = true
		switch {
		case s.since == "" && !inTarget[s.key]:
			s.since = next
		case s.since != "" && minor(s.since) <= target && !inTarget[s.key]:
			log.Printf("warning: %s is marked as added in %s but is not in the target release", s.key, s.since)
		}
		if p := since[s.parent]; p != "" && (s.since == "" || minor(p) > minor(s.since)) {
			s.since = p
		}
		since[s.ident] = s.since
	}
	files := map[string][]section{}
	for _, s := range main.sections {
		file := strings.SplitN(s.doc, "/", 2)[0]
		files[file] = append(files[file], s)
	}
	write("versions_gen.go", fmt.Sprintf("// Target is the spec release Crychic conforms to: the one the dev shell's\n// MATRIX_SPEC holds. Raise it by moving that input to a newer tag.\nvar Target = release(%q)\n\n// Next is the release the spec's main branch is preparing.\nvar Next = release(%q)\n", "1."+strconv.Itoa(target), next))
	write("changelog_gen.go", changelog(targetRoot, target))
	write("names_gen.go", inventory(main, targetTree))
	names := map[string]string{"client-server-api": "client_server", "server-server-api": "server_server", "appendices": "appendices", "olm-megolm": "olm_megolm", "rooms": "room_versions"}
	for file, ss := range files {
		var b bytes.Buffer
		b.WriteString("var (\n")
		for _, s := range ss {
			fmt.Fprintf(&b, "	%s = section(Section{Title: %q, Doc: %q", s.ident, s.title, s.doc)
			if s.anchor != "" {
				fmt.Fprintf(&b, ", Anchor: %q", s.anchor)
			}
			if s.parent != "" {
				fmt.Fprintf(&b, ", Parent: %s", s.parent)
			}
			if s.desktopRequired {
				b.WriteString(", DesktopRequired: true")
			}
			if s.since != "" {
				fmt.Fprintf(&b, ", Since: release(%q)", s.since)
			}
			b.WriteString("})\n")
		}
		b.WriteString(")\n")
		write(names[file]+"_gen.go", b.String())
	}
}

// reviewedAPIs are the changelog sections whose documents the tree covers.
var reviewedAPIs = []string{"Client-Server API", "Server-Server API", "Room Versions", "Olm & Megolm", "Appendices"}

var (
	changeLine = regexp.MustCompile(`^- (.*?)\s*\(((?:\[#\d+\]\([^)]*\)(?:, )?)+)\)\s*$`)
	changePR   = regexp.MustCompile(`\[#(\d+)\]`)
	mdLink     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mscRef     = regexp.MustCompile(`\bMSC(\d+)\b`)
)

// changelog writes the entries of the target release's changelog in the
// reviewed sections.
func changelog(root string, target int) string {
	data, err := os.ReadFile(filepath.Join(root, "content", "changelog", "v1."+strconv.Itoa(target)+".md"))
	if err != nil {
		log.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteString("// targetChanges is Target's changelog, without the sections of APIs\n// Crychic does not use.\nvar targetChanges = []Change{\n")
	api, category := "", ""
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			api = strings.TrimPrefix(line, "## ")
		case strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**"):
			category = strings.Trim(line, "*")
		case strings.HasPrefix(line, "- ") && slices.Contains(reviewedAPIs, api):
			m := changeLine.FindStringSubmatch(line)
			if m == nil {
				log.Fatalf("changelog entry without pull requests: %s", line)
			}
			text := mdLink.ReplaceAllString(m[1], "$1")
			var prs, mscs []string
			for _, pr := range changePR.FindAllStringSubmatch(m[2], -1) {
				prs = append(prs, pr[1])
			}
			for _, msc := range mscRef.FindAllStringSubmatch(text, -1) {
				mscs = append(mscs, msc[1])
			}
			fmt.Fprintf(&b, "\t{API: %q, Category: %q, Text: %q, PRs: []int{%s}", api, category, text, strings.Join(prs, ", "))
			if len(mscs) > 0 {
				fmt.Fprintf(&b, ", MSCs: []int{%s}", strings.Join(mscs, ", "))
			}
			b.WriteString("},\n")
		}
	}
	b.WriteString("}\n")
	return b.String()
}

// inventory writes each section's m.* identifiers: those Target names, and
// those only the main branch names.
func inventory(main, target *tree) string {
	var released, next bytes.Buffer
	released.WriteString("// releasedNames lists the m.* identifiers each section names in Target.\nvar releasedNames = map[*Section][]string{\n")
	next.WriteString("// nextNames lists the m.* identifiers only the spec's main branch names.\nvar nextNames = map[*Section][]string{\n")
	quote := func(names []string) string {
		q := make([]string, len(names))
		for i, n := range names {
			q[i] = strconv.Quote(n)
		}
		return strings.Join(q, ", ")
	}
	for _, s := range main.sections {
		inTarget := map[string]bool{}
		for _, n := range target.names[s.key] {
			inTarget[n] = true
		}
		var rel, nxt []string
		for _, n := range main.names[s.key] {
			if inTarget[n] {
				rel = append(rel, n)
			} else {
				nxt = append(nxt, n)
			}
		}
		for _, list := range []struct {
			b     *bytes.Buffer
			names []string
		}{{&released, rel}, {&next, nxt}} {
			slices.Sort(list.names)
			if names := slices.Compact(list.names); len(names) > 0 {
				fmt.Fprintf(list.b, "\t%s: {%s},\n", s.ident, quote(names))
			}
		}
	}
	released.WriteString("}\n\n")
	next.WriteString("}\n\n")
	var other []string
	for _, doc := range otherAPIs {
		for _, h := range target.readPage(filepath.Join(target.root, "content", doc+".md"), "") {
			other = append(other, h.names...)
		}
	}
	slices.Sort(other)
	return released.String() + next.String() +
		"// otherAPINames lists the m.* identifiers Target names in the APIs the\n// section tree leaves out.\nvar otherAPINames = []string{" + quote(slices.Compact(other)) + "}\n"
}

// otherAPIs are the spec documents the section tree leaves out, whose
// identifiers a client may still use.
var otherAPIs = []string{"identity-service-api", "application-service-api", "push-gateway-api"}

func write(name, body string) {
	src := []byte("// Code generated by internal/spec/internal/gen from the Matrix spec; DO NOT EDIT.\n\npackage spec\n\n" + body)
	out, err := format.Source(src)
	if err != nil {
		log.Fatalf("%s: %v", name, err)
	}
	if err := os.WriteFile(name, out, 0o644); err != nil {
		log.Fatal(err)
	}
}
