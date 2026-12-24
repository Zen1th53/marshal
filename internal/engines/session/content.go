package session

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// File is a file that the user attached.
type File struct{ Path, Name string }

const (
	mostText    = 256 << 10 // of a text that goes into the message itself
	mostPicture = 10 << 20
)

// content is what the engine gets for a message. The text comes first. A picture
// or a short text goes along whole; of any other file the engine gets the place.
func content(text string, files []File, can abilities) (blocks []any, problem string) {
	if strings.TrimSpace(text) != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, file := range files {
		name := first(file.Name, filepath.Base(file.Path))
		path, err := filepath.Abs(file.Path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || !info.Mode().IsRegular() {
			return nil, "The file " + oneLine(name, 120) + " could not be read, so the message was not sent."
		}
		uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
		var data []byte
		if info.Size() <= mostPicture {
			if data, err = os.ReadFile(path); err != nil {
				return nil, "The file " + oneLine(name, 120) + " could not be read, so the message was not sent."
			}
		}
		kind, _, _ := mime.ParseMediaType(http.DetectContentType(data))
		switch {
		case can.pictures && slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, kind):
			blocks = append(blocks, map[string]any{"type": "image", "mimeType": kind, "data": data}) // written as base64
		case can.texts && len(data) > 0 && len(data) <= mostText && utf8.Valid(data):
			blocks = append(blocks, map[string]any{"type": "resource", "resource": map[string]string{"uri": uri, "text": string(data)}})
		default:
			blocks = append(blocks, map[string]any{"type": "resource_link", "uri": uri, "name": name})
		}
	}
	if len(blocks) == 0 {
		return nil, "The message is empty."
	}
	return blocks, ""
}
