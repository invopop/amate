package gallery

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/invopop/merino"
)

// The web-platform-tests are served from this host: every URL a test
// reaches, root-relative paths included, maps to a file under the WPT
// root, and nothing else is fetched.
const wptHost = "web-platform.test"

// wptDPI rasterises reftests at one pixel per CSS pixel, the scale they
// are written for: at any other, an edge on a whole CSS pixel can fall
// inside a device pixel and be smoothed differently in the test and the
// reference.
const wptDPI = 96

// Test kinds, as WPT names them.
const (
	kindReftest = "reftest"
	kindCrash   = "crashtest"
	kindVisual  = "visual"
)

// wptTest is a test document and what decides its result.
type wptTest struct {
	path       string   // from the WPT root, slash-separated
	kind       string   // reftest, crashtest or visual
	matches    []string // references the test must look like
	mismatches []string // references it must not look like
	maxDiff    int      // per-channel difference a pixel may have (meta fuzzy)
	maxPixels  int      // pixels that may differ (meta fuzzy)
}

var (
	docExts = map[string]bool{".html": true, ".htm": true, ".xht": true, ".xhtml": true}
	// WPT treats these as references or helpers, not tests.
	notTestDirs = map[string]bool{"support": true, "reference": true, "references": true, "resources": true}
	refName     = regexp.MustCompile(`(^|[-_])(not)?ref([-_.]|$)`)
)

// wptTests finds the tests under the css folders of the WPT root.
func wptTests(root string) ([]*wptTest, error) {
	var tests []*wptTest
	refs := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "css"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if notTestDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		ext := filepath.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		if !docExts[ext] || refName.MatchString(stem) || strings.HasSuffix(stem, "-manual") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		t := parseTest(filepath.ToSlash(rel), src)
		for _, r := range append(t.matches, t.mismatches...) {
			refs[r] = true
		}
		tests = append(tests, t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A document another test compares against is a reference, whatever
	// its name.
	kept := tests[:0]
	for _, t := range tests {
		if !refs[t.path] || t.kind == kindReftest {
			kept = append(kept, t)
		}
	}
	return kept, nil
}

// parseTest reads a test's references and fuzzy tolerance.
func parseTest(rel string, src []byte) *wptTest {
	t := &wptTest{path: rel, kind: kindVisual}
	if strings.HasSuffix(strings.TrimSuffix(path.Base(rel), path.Ext(rel)), "-crash") || strings.Contains(rel, "/crashtests/") {
		t.kind = kindCrash
	}
	z := html.NewTokenizer(bytes.NewReader(src))
	for {
		switch z.Next() {
		case html.ErrorToken:
			if len(t.matches)+len(t.mismatches) > 0 {
				t.kind = kindReftest
			}
			return t
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, attrs := token(z)
			switch {
			case tag == "link" && (attrs["rel"] == "match" || attrs["rel"] == "mismatch") && attrs["href"] != "":
				ref := resolveTestRef(rel, attrs["href"])
				if attrs["rel"] == "match" {
					t.matches = append(t.matches, ref)
				} else {
					t.mismatches = append(t.mismatches, ref)
				}
			case tag == "meta" && attrs["name"] == "fuzzy":
				t.maxDiff, t.maxPixels = parseFuzzy(attrs["content"])
			}
		}
	}
}

func token(z *html.Tokenizer) (string, map[string]string) {
	name, more := z.TagName()
	attrs := map[string]string{}
	for more {
		var k, v []byte
		k, v, more = z.TagAttr()
		attrs[string(k)] = string(v)
	}
	return string(name), attrs
}

// resolveTestRef turns a reference href into a path from the WPT root.
func resolveTestRef(test, href string) string {
	if href == "about:blank" {
		return href
	}
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		href = href[:i]
	}
	if strings.HasPrefix(href, "/") {
		return strings.TrimPrefix(path.Clean(href), "/")
	}
	return strings.TrimPrefix(path.Clean("/"+path.Join(path.Dir(test), href)), "/")
}

// parseFuzzy reads the upper bounds of a fuzzy meta:
// "maxDifference=0-2;totalPixels=0-300", "0-2;0-300" or "2;300",
// optionally after a "reference.html:" prefix.
func parseFuzzy(content string) (maxDiff, maxPixels int) {
	if i := strings.LastIndex(content, ":"); i >= 0 {
		content = content[i+1:]
	}
	parts := strings.Split(content, ";")
	vals := make([]int, 0, 2)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if i := strings.Index(p, "="); i >= 0 {
			p = p[i+1:]
		}
		if i := strings.Index(p, "-"); i >= 0 {
			p = p[i+1:]
		}
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0, 0
		}
		vals = append(vals, n)
	}
	if len(vals) != 2 {
		return 0, 0
	}
	return vals[0], vals[1]
}

// wptFetch serves the test host from the WPT root.
func wptFetch(root string) merino.Fetcher {
	return func(_ context.Context, raw string) ([]byte, error) {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		if h := u.Hostname(); h != wptHost && !strings.HasSuffix(h, "."+wptHost) {
			return nil, fmt.Errorf("%s: not a test resource", raw)
		}
		return os.ReadFile(filepath.Join(root, filepath.FromSlash(path.Clean("/"+u.Path))))
	}
}

// runWPT runs every test and writes wpt/results.tsv.
func runWPT(ctx context.Context, o Options) error {
	root := filepath.Join(o.Root, "wpt")
	tests, err := wptTests(root)
	if err != nil {
		return err
	}
	fetch := wptFetch(root)
	lines := make([]string, len(tests))
	parallel(o.Workers, len(tests), func(i int) {
		t := tests[i]
		result, detail := runTest(ctx, root, t, fetch)
		lines[i] = strings.Join([]string{t.path, t.kind, result, detail}, "\t")
	})
	counts := map[string]int{}
	for _, l := range lines {
		f := strings.Split(l, "\t")
		counts[f[1]+" "+f[2]]++
	}
	_, _ = fmt.Fprintf(o.Log, "wpt: %d tests\n", len(tests))
	for _, k := range sortedKeys(counts) {
		_, _ = fmt.Fprintf(o.Log, "  %-20s %d\n", k, counts[k])
	}
	return writeTSV(filepath.Join(root, "results.tsv"), "test\tkind\tresult\tdetail", lines)
}

// runTest renders a test and, for a reftest, its references, and
// compares the pages.
func runTest(ctx context.Context, root string, t *wptTest, fetch merino.Fetcher) (result, detail string) {
	got, err := renderTest(ctx, root, t.path, fetch)
	switch {
	case err != nil && t.kind == kindCrash && !strings.HasPrefix(err.Error(), "internal error"):
		// A crash test only asks that the renderer survive the document;
		// refusing it with an error does.
		return "pass", oneLine(err)
	case err != nil:
		return "error", oneLine(err)
	}
	switch t.kind {
	case kindCrash:
		return "pass", ""
	case kindVisual:
		return "rendered", fmt.Sprintf("%d pages", len(got))
	}
	for _, ref := range t.matches {
		want, err := renderTest(ctx, root, ref, fetch)
		if err != nil {
			return "error", "reference " + ref + ": " + oneLine(err)
		}
		if d := comparePages(got, want, t.maxDiff, t.maxPixels); d != "" {
			return "fail", d + " (" + ref + ")"
		}
	}
	for _, ref := range t.mismatches {
		want, err := renderTest(ctx, root, ref, fetch)
		if err != nil {
			return "error", "reference " + ref + ": " + oneLine(err)
		}
		if comparePages(got, want, t.maxDiff, t.maxPixels) == "" {
			return "fail", "matches " + ref
		}
	}
	return "pass", ""
}

func renderTest(ctx context.Context, root, rel string, fetch merino.Fetcher) ([]image.Image, error) {
	if rel == "about:blank" {
		pdf, err := merino.Render(ctx, []byte("<!doctype html>"), merino.Options{})
		if err != nil {
			return nil, err
		}
		return rasterise(ctx, pdf, wptDPI)
	}
	pdf, err := renderFile(ctx, filepath.Join(root, filepath.FromSlash(rel)), "http://"+wptHost+"/"+rel, fetch)
	if err != nil {
		return nil, err
	}
	return rasterise(ctx, pdf, wptDPI)
}

// comparePages says how two renderings differ, or "" when every pixel
// is within the tolerance.
func comparePages(got, want []image.Image, maxDiff, maxPixels int) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%d pages, reference %d", len(got), len(want))
	}
	differ, worst := 0, 0
	for i := range got {
		a, b := got[i].Bounds(), want[i].Bounds()
		if a.Size() != b.Size() {
			return fmt.Sprintf("page %d is %v, reference %v", i+1, a.Size(), b.Size())
		}
		for y := 0; y < a.Dy(); y++ {
			for x := 0; x < a.Dx(); x++ {
				d := pixelDiff(got[i].At(a.Min.X+x, a.Min.Y+y).RGBA, want[i].At(b.Min.X+x, b.Min.Y+y).RGBA)
				if d > 0 {
					differ++
					worst = max(worst, d)
				}
			}
		}
	}
	if differ > maxPixels || worst > maxDiff {
		return fmt.Sprintf("%d pixels differ, by up to %d", differ, worst)
	}
	return ""
}

// pixelDiff is the largest 8-bit channel difference of two colours.
func pixelDiff(a, b func() (r, g, b, a uint32)) int {
	ar, ag, ab, aa := a()
	br, bg, bb, ba := b()
	d := 0
	for _, p := range [][2]uint32{{ar, br}, {ag, bg}, {ab, bb}, {aa, ba}} {
		x, y := int(p[0]>>8), int(p[1]>>8)
		if x > y {
			d = max(d, x-y)
		} else {
			d = max(d, y-x)
		}
	}
	return d
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
