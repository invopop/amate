// Command merino renders an HTML file to PDF.
//
//	merino [-debug] <in.html> <out.pdf>
//	merino [-debug] <jobdir> <out.pdf>   # a job directory
//
// A job directory holds data.html, job.json (attachments, PDF profile,
// XMP, scripting) and the attachment files; it is the format the
// evaluation harness hands to candidates.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"time"

	"github.com/invopop/merino"
)

type job struct {
	Attachments []struct {
		Filename     string `json:"filename"`
		Description  string `json:"description"`
		Relationship string `json:"relationship"`
	} `json:"attachments"`
	PDFProfile string `json:"pdf_profile"`
	Javascript bool   `json:"javascript"`
	PDFXMP     string `json:"pdf_xmp"`
	Creator    string `json:"creator"`
}

func main() {
	debug := flag.Bool("debug", false, "dump the fragment tree to stderr")
	noSys := flag.Bool("no-system-fonts", false, "do not fall back to system fonts")
	scripting := flag.Bool("scripting", false, "run the document's JavaScript (post-layout hooks)")
	var fontDirs multiFlag
	flag.Var(&fontDirs, "fonts", "directory of font files to make available by family name (repeatable; MERINO_FONTS lists more, colon-separated)")
	cpuProfile := flag.String("cpuprofile", "", "write a CPU profile to this file")
	memProfile := flag.String("memprofile", "", "write an allocation profile to this file at the end")
	flag.Parse()
	if *cpuProfile != "" {
		pf, err := os.Create(*cpuProfile)
		if err != nil {
			fail(err)
		}
		if err := pprof.StartCPUProfile(pf); err != nil {
			fail(err)
		}
		defer pprof.StopCPUProfile()
	}
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: merino [-debug] <in.html|jobdir> <out.pdf>")
		os.Exit(2)
	}
	in, out := flag.Arg(0), flag.Arg(1)
	opts := merino.Options{SystemFonts: !*noSys, Scripting: *scripting, FontDirs: fontDirs}
	for _, d := range strings.Split(os.Getenv("MERINO_FONTS"), ":") {
		if d != "" {
			opts.FontDirs = append(opts.FontDirs, d)
		}
	}
	if *debug {
		opts.Debug = os.Stderr
	}
	var src []byte
	st, err := os.Stat(in)
	if err != nil {
		fail(err)
	}
	if st.IsDir() {
		opts.Base = in
		src, err = os.ReadFile(filepath.Join(in, "data.html"))
		if err != nil {
			fail(err)
		}
		if jb, err := os.ReadFile(filepath.Join(in, "job.json")); err == nil {
			var j job
			if err := json.Unmarshal(jb, &j); err != nil {
				fail(fmt.Errorf("job.json: %w", err))
			}
			opts.PDFProfile = j.PDFProfile
			opts.Scripting = opts.Scripting || j.Javascript
			opts.Creator = j.Creator
			if strings.HasPrefix(j.PDFXMP, "data:") {
				if i := strings.IndexByte(j.PDFXMP, ','); i >= 0 {
					if b, err := base64.StdEncoding.DecodeString(j.PDFXMP[i+1:]); err == nil {
						opts.XMP = b
					}
				}
			}
			for _, a := range j.Attachments {
				data, err := os.ReadFile(filepath.Join(in, filepath.Base(a.Filename)))
				if err != nil {
					fail(fmt.Errorf("attachment %s: %w", a.Filename, err))
				}
				opts.Attachments = append(opts.Attachments, merino.Attachment{Filename: a.Filename,
					Description: a.Description, Relationship: a.Relationship, Data: data})
			}
		}
	} else {
		opts.Base = filepath.Dir(in)
		src, err = os.ReadFile(in)
		if err != nil {
			fail(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	pdf, err := merino.Render(ctx, src, opts)
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(out, pdf, 0o644); err != nil {
		fail(err)
	}
	if *debug {
		fmt.Fprintf(os.Stderr, "wrote %s (%d bytes) in %s\n", out, len(pdf), time.Since(start).Round(time.Millisecond))
	}
	if *memProfile != "" {
		pf, err := os.Create(*memProfile)
		if err != nil {
			fail(err)
		}
		if err := pprof.Lookup("allocs").WriteTo(pf, 0); err != nil {
			fail(err)
		}
		if err := pf.Close(); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "merino:", err)
	os.Exit(1)
}

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }
