// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command drift compares Crychic's Matrix registry with upstream: the latest
// spec release against spec.Target, and each registered proposal's status
// against its pull request on GitHub and the spec's main branch in
// MATRIX_SPEC_MAIN. It needs the gh CLI, signed in, and exits 1 on drift or 2 on error.
// Run it as nix run .#matrix-drift from the repository root.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"maunium.net/go/mautrix"

	"crychic/internal/msc"
	"crychic/internal/spec"
)

var mscRef = regexp.MustCompile(`\bMSC(\d+)\b`)

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}

func gh(args ...string) []byte {
	out, err := exec.Command("gh", args...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			fail("gh %s: %v: %s", strings.Join(args, " "), err, ee.Stderr)
		}
		fail("gh %s: %v", strings.Join(args, " "), err)
	}
	return out
}

// pullRequest is the GitHub state of a proposal.
type pullRequest struct {
	State  string
	Merged bool
	Labels struct{ Nodes []struct{ Name string } }
}

func (pr pullRequest) has(label string) bool {
	return slices.ContainsFunc(pr.Labels.Nodes, func(l struct{ Name string }) bool { return l.Name == label })
}

func pullRequests(numbers []int) map[int]pullRequest {
	var q strings.Builder
	q.WriteString(`{repository(owner:"matrix-org",name:"matrix-spec-proposals"){`)
	for _, n := range numbers {
		fmt.Fprintf(&q, "p%d:pullRequest(number:%d){state merged labels(first:50){nodes{name}}} ", n, n)
	}
	q.WriteString("}}")
	var resp struct {
		Data struct{ Repository map[string]pullRequest }
	}
	if err := json.Unmarshal(gh("api", "graphql", "-f", "query="+q.String()), &resp); err != nil {
		fail("%v", err)
	}
	out := map[int]pullRequest{}
	for key, pr := range resp.Data.Repository {
		n, _ := strconv.Atoi(strings.TrimPrefix(key, "p"))
		out[n] = pr
	}
	return out
}

// specMentions maps each proposal the main branch names to the first release
// whose changelog names it, or to an empty version when only an unreleased
// newsfragment does.
func specMentions(root string) map[int]mautrix.SpecVersion {
	out := map[int]mautrix.SpecVersion{}
	scan := func(path string, v mautrix.SpecVersion) {
		data, err := os.ReadFile(path)
		if err != nil {
			fail("%v", err)
		}
		for _, m := range mscRef.FindAllStringSubmatch(string(data), -1) {
			n, _ := strconv.Atoi(m[1])
			if prev, ok := out[n]; !ok || !v.IsEmpty() && (prev.IsEmpty() || v.LessThan(prev)) {
				out[n] = v
			}
		}
	}
	releases, _ := filepath.Glob(filepath.Join(root, "content", "changelog", "v1.*.md"))
	for _, path := range releases {
		scan(path, mautrix.MustParseSpecVersion(strings.TrimSuffix(filepath.Base(path), ".md")))
	}
	fragments, _ := filepath.Glob(filepath.Join(root, "changelogs", "*", "newsfragments", "*"))
	for _, path := range fragments {
		scan(path, mautrix.SpecVersion{})
	}
	return out
}

var statusNames = map[msc.Status]string{msc.Open: "Open", msc.Accepted: "Accepted", msc.Unreleased: "Unreleased", msc.Released: "Released", msc.Abandoned: "Abandoned"}

// expected is the status the evidence gives a proposal, following the table
// in the matrix-compat skill.
func expected(pr pullRequest, mention mautrix.SpecVersion, mentioned bool) (msc.Status, mautrix.SpecVersion) {
	switch {
	case mentioned && !mention.IsEmpty():
		return msc.Released, mention
	case mentioned:
		return msc.Unreleased, mautrix.SpecVersion{}
	case pr.Merged, pr.has("disposition-merge") && pr.has("finished-final-comment-period"):
		return msc.Accepted, mautrix.SpecVersion{}
	case pr.State == "CLOSED", pr.has("abandoned"), pr.has("rejected"), pr.has("obsolete"), pr.has("disposition-close"):
		return msc.Abandoned, mautrix.SpecVersion{}
	default:
		return msc.Open, mautrix.SpecVersion{}
	}
}

// lockDate is when the dev flake's lock last moved input.
func lockDate(input string) string {
	var lock struct {
		Nodes map[string]struct{ Locked struct{ LastModified int64 } }
	}
	data, err := os.ReadFile(filepath.Join("nix", "dev", "flake.lock"))
	if err == nil {
		err = json.Unmarshal(data, &lock)
	}
	if err != nil {
		fail("%v", err)
	}
	return time.Unix(lock.Nodes[input].Locked.LastModified, 0).UTC().Format(time.DateOnly)
}

func main() {
	root := os.Getenv("MATRIX_SPEC_MAIN")
	if root == "" {
		fail("MATRIX_SPEC_MAIN is unset; run nix run .#matrix-drift")
	}
	drift := false
	report := func(format string, args ...any) {
		drift = true
		fmt.Printf(format+"\n", args...)
	}

	fmt.Printf("spec main as locked on %s; update with nix flake update --flake ./nix/dev matrix-spec-main\n", lockDate("matrix-spec-main"))
	latest := mautrix.MustParseSpecVersion(strings.TrimSpace(string(gh("api", "repos/matrix-org/matrix-spec/releases/latest", "--jq", ".tag_name"))))
	if latest.GreaterThan(spec.Target) {
		report("spec %s is out; Target is %s: review the new release", latest, spec.Target)
	}

	proposals := msc.All()
	numbers := make([]int, len(proposals))
	for i, p := range proposals {
		numbers[i] = p.Number
	}
	prs := pullRequests(numbers)
	mentions := specMentions(root)
	for _, p := range proposals {
		pr, ok := prs[p.Number]
		if !ok {
			report("%s: no pull request on GitHub", p)
			continue
		}
		mention, mentioned := mentions[p.Number]
		status, release := expected(pr, mention, mentioned)
		switch {
		case status != p.Status:
			report("%s %q: registered %s, upstream says %s%s", p, p.Title, statusNames[p.Status], statusNames[status], suffix(release))
		case status == msc.Released && release != p.Spec:
			report("%s %q: registered in %s, upstream says %s", p, p.Title, p.Spec, release)
		}
		if pr.has("obsolete") && p.Status != msc.Abandoned {
			report("%s is obsolete upstream: find its successor before changing code", p)
		}
	}
	if drift {
		os.Exit(1)
	}
	fmt.Println("no drift")
}

func suffix(v mautrix.SpecVersion) string {
	if v.IsEmpty() {
		return ""
	}
	return " in " + v.String()
}
