package pdf

import (
	"regexp"
	"strings"
	"testing"
)

// TestLinksAndOutlines checks that a link to a named place gets its
// destination once the place is known, that a link to nothing stays a
// dead link, and that bookmarks nest by level with their counts.
func TestLinksAndOutlines(t *testing.T) {
	out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
		p1 := d.AddPage(595, 842)
		p1.LinkTo(50, 100, 80, 12, "second")
		p1.LinkTo(50, 120, 80, 12, "missing")
		p1.Bookmark(1, " One ", 10, 20)
		p1.Bookmark(2, "One point one", 10, 200)
		p2 := d.AddPage(595, 842)
		p2.Anchor("second", 36, 60)
		p2.Anchor("second", 0, 0) // the first wins
		p2.Bookmark(1, "Two", 10, 30)
	})
	page2 := regexp.MustCompile(`(\d+) 0 obj\n<< /Type /Page /Parent \d+ 0 R /MediaBox \[0 0 595 842\]`).FindAllStringSubmatch(out, -1)
	if len(page2) != 2 {
		t.Fatalf("%d pages", len(page2))
	}
	wantDest := "/Dest [" + page2[1][1] + " 0 R /XYZ 0 782 0]"
	if !strings.Contains(out, "/Rect [50 730 130 742] /Border [0 0 0] "+wantDest) {
		t.Errorf("link not resolved: %s", regexp.MustCompile(`/Subtype /Link[^>]*`).FindString(out))
	}
	if !strings.Contains(out, "/Rect [50 710 130 722] /Border [0 0 0] >>") {
		t.Error("the link to nothing should have no destination")
	}
	root := regexp.MustCompile(`/Type /Outlines /First (\d+) 0 R /Last (\d+) 0 R /Count 3`).FindStringSubmatch(out)
	if root == nil {
		t.Fatal("no outline root with three entries")
	}
	rootObj := regexp.MustCompile(`(\d+) 0 obj\n<< /Type /Outlines`).FindStringSubmatch(out)
	oneObj := regexp.MustCompile(`(\d+) 0 obj\n<< /Title \(One\)`).FindStringSubmatch(out)
	subObj := regexp.MustCompile(`(\d+) 0 obj\n<< /Title \(One point one\)`).FindStringSubmatch(out)
	twoObj := regexp.MustCompile(`(\d+) 0 obj\n<< /Title \(Two\)`).FindStringSubmatch(out)
	if rootObj == nil || oneObj == nil || subObj == nil || twoObj == nil {
		t.Fatal("bookmark objects missing")
	}
	for _, want := range []string{
		"<< /Title (One) /Parent " + rootObj[1] + " 0 R /Dest [" + page2[0][1] + " 0 R /XYZ 0 822 0] /Next " + twoObj[1] + " 0 R /First " + subObj[1] + " 0 R /Last " + subObj[1] + " 0 R /Count 1 >>",
		"<< /Title (One point one) /Parent " + oneObj[1] + " 0 R /Dest [" + page2[0][1] + " 0 R /XYZ 0 642 0] >>",
		"<< /Title (Two) /Parent " + rootObj[1] + " 0 R /Dest [" + page2[1][1] + " 0 R /XYZ 0 812 0] /Prev " + oneObj[1] + " 0 R >>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("outline lacks %s", want)
		}
	}
	if !strings.Contains(out, "/Outlines ") {
		t.Error("catalog lacks the outlines")
	}
}
