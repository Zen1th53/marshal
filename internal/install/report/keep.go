package report

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/install/report/history"
	"github.com/Zen1th53/marshal/internal/install/report/send"
)

// Keep writes a prepared report to a file and sends nothing. The report stays
// open, so it can still be sent. A second click leads to the same file.
func (r *Reporter) Keep(id string) Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, err := r.open(id)
	if err != nil {
		return Outcome{Sentence: err.Error()}
	}
	if !filepath.IsAbs(r.Folder) {
		return Outcome{Sentence: "There is no folder to write the report to."}
	}
	if d.file != "" {
		if info, err := os.Lstat(d.file); !errors.Is(err, os.ErrNotExist) {
			if err == nil && info.Mode().IsRegular() {
				if f, err := os.Open(d.file); err == nil {
					defer f.Close()
					want, _ := send.Readable(d.body)
					data, err := io.ReadAll(io.LimitReader(f, int64(len(want)+1)))
					if err == nil && bytes.Equal(data, want) {
						return kept(d.file)
					}
				}
			}
			return Outcome{Sentence: "Marshal could not verify the saved report and left it unchanged."}
		}
	}
	file, err := send.Write(r.Folder, d.body)
	if err != nil {
		return Outcome{Sentence: "The report could not be written to a file in " + r.Folder + "."}
	}
	d.file = file
	o := kept(file)
	r.remember(d.summary, &o)
	return o
}

func kept(file string) Outcome {
	return Outcome{Sentence: "The report is in the file " + file + ". Nothing was sent.", File: file}
}

// File returns a prepared report as a file to download. The report stays open.
func (r *Reporter) File(id string) (name string, content []byte, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, err := r.open(id)
	if err != nil {
		return "", nil, err
	}
	content, err = send.Readable(d.body)
	return "marshal-report-" + d.id + ".json", content, err
}

// open returns a report that can be sent. It needs mu.
func (r *Reporter) open(id string) (*draft, error) {
	for i := range r.drafts {
		if d := &r.drafts[i]; d.id == id {
			if d.empty {
				return nil, errors.New(writeFirst)
			}
			return d, nil
		}
	}
	return nil, errors.New(noLonger)
}

// Earlier returns what became of the last reports, the newest first. The File of
// one that is no longer there is empty, and its Sentence does not lead to it.
func (r *Reporter) Earlier() []history.Entry {
	if !filepath.IsAbs(r.Folder) {
		return nil
	}
	all := history.Last(r.Folder)
	for i, e := range all {
		if e.File == "" {
			continue
		}
		if _, err := os.Stat(e.File); errors.Is(err, fs.ErrNotExist) {
			all[i].File = ""
			all[i].Sentence = "The report was kept in a file that is no longer there."
		}
	}
	return all
}
