package app

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

func pictureStore(t *testing.T) (*PictureStore, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	return NewPictureStore(root), root
}

func pngPicture(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func putPicture(t *testing.T, s *PictureStore, conversation string) string {
	t.Helper()
	picture, err := s.Put(conversation, pngPicture(t))
	if err != nil {
		t.Fatal(err)
	}
	return picture.ID
}

func pictureFiles(t *testing.T, root string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(statepath.Path(root, pictureFolder))
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestPictureStaysUntilItIsRemoved(t *testing.T) {
	s, root := pictureStore(t)
	one, two := putPicture(t, s, "c"), putPicture(t, s, "c")
	if err := s.Check("c", []string{one, two}); err != nil {
		t.Fatal(err)
	}
	// A message that waits outlives the host; a refused one is read again.
	for range 2 {
		s = NewPictureStore(root)
		got, err := s.Read("c", []string{two, one})
		if err != nil || len(got) != 2 || got[0].ID != two || got[1].ID != one || got[0].Type != "image/png" || !bytes.Equal(got[0].Data, pngPicture(t)) {
			t.Fatalf("%+v, %v", got, err)
		}
	}
	for _, entry := range pictureFiles(t, root) {
		if info, err := entry.Info(); err != nil || info.Mode() != 0o600 {
			t.Fatalf("%v, %v", info.Mode(), err)
		}
	}
	if info, err := os.Stat(statepath.Path(root, pictureFolder)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("%v, %v", info.Mode(), err)
	}

	for range 2 {
		if err := s.Remove("c", one); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Read("c", []string{two, one}); !errors.Is(err, ErrPictureGone) || got != nil {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := s.Remove("c", two); err != nil {
		t.Fatal(err)
	}
	if left := pictureFiles(t, root); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestPictureBelongsToItsConversation(t *testing.T) {
	s, _ := pictureStore(t)
	id := putPicture(t, s, "c")
	for _, bad := range []string{id, "", "../state.db", strings.ToUpper(id) + "x", strings.Repeat("g", pictureIDLetter)} {
		if _, err := s.Read("other", []string{bad}); !errors.Is(err, ErrPictureGone) {
			t.Fatalf("%q: %v", bad, err)
		}
		if err := s.Remove("other", bad); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Check("c", []string{id}); err != nil {
		t.Fatal(err)
	}
}

func TestPictureTypeComesFromTheData(t *testing.T) {
	s, _ := pictureStore(t)
	plain := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	var jpegData, gifData bytes.Buffer
	if err := errors.Join(jpeg.Encode(&jpegData, plain, nil), gif.Encode(&gifData, plain, nil)); err != nil {
		t.Fatal(err)
	}
	for want, data := range map[string][]byte{
		"image/png": pngPicture(t), "image/jpeg": jpegData.Bytes(), "image/gif": gifData.Bytes(),
		"image/webp": []byte("RIFF\x04\x00\x00\x00WEBPVP8 "),
	} {
		if got, err := s.Put("c", data); err != nil || got.Type != want || got.Data != nil {
			t.Fatalf("%s: %+v, %v", want, got, err)
		}
	}
	for _, data := range []string{"", "text", "<svg xmlns=\"http://www.w3.org/2000/svg\"/>", "%PDF-1.7", string(pngPicture(t)[:12]), "BM\x00\x00\x00\x00"} {
		if _, err := s.Put("c", []byte(data)); !errors.Is(err, ErrPictureType) {
			t.Fatalf("%q: %v", data, err)
		}
	}
}

func TestPictureLimits(t *testing.T) {
	s, root := pictureStore(t)
	largest := append(pngPicture(t), make([]byte, MessagePictureBytes)...)[:MessagePictureBytes]
	if _, err := s.Put("big", append(largest, 0)); !errors.Is(err, ErrPictureSize) {
		t.Fatal(err)
	}
	if _, err := s.Put("big", largest); err != nil {
		t.Fatal(err)
	}

	// Pictures that arrive together do not pass the limit together.
	var ids []string
	var mu sync.Mutex
	var wait sync.WaitGroup
	data := pngPicture(t)
	for range conversationPictures + 5 {
		wait.Go(func() {
			picture, err := s.Put("c", data)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ids = append(ids, picture.ID)
			} else if !errors.Is(err, ErrPictureRoom) {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if len(ids) != conversationPictures {
		t.Fatalf("%d pictures", len(ids))
	}
	if err := s.Check("c", ids[:MessagePictures]); err != nil {
		t.Fatal(err)
	}
	if err := s.Check("c", ids[:MessagePictures+1]); !errors.Is(err, ErrPictureCount) {
		t.Fatal(err)
	}
	if _, err := s.Read("c", ids[:MessagePictures+1]); !errors.Is(err, ErrPictureCount) {
		t.Fatal(err)
	}
	if err := s.Remove("c", ids[0]); err != nil {
		t.Fatal(err)
	}
	putPicture(t, s, "c")

	// The project has a limit over all conversations.
	full := statepath.Path(root, pictureFolder, pictureFile(conversationKey("full"), strings.Repeat("0", pictureIDLetter)))
	if err := os.WriteFile(full, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(full, projectPictureBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("new", data); !errors.Is(err, ErrPictureRoom) {
		t.Fatal(err)
	}
}

func TestUnusedPicturesAreRemoved(t *testing.T) {
	s, root := pictureStore(t)
	if err := s.RemoveUnused(nil); err != nil {
		t.Fatal(err)
	}
	waits, left := putPicture(t, s, "c"), putPicture(t, s, "c")
	// A host that ended while it saved a picture leaves a part of it.
	part := statepath.Path(root, pictureFolder, pictureUnsaved+"part")
	if err := os.WriteFile(part, []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	used := map[string][]string{"c": {waits}}
	if err := s.RemoveUnused(used); err != nil {
		t.Fatal(err)
	}
	if err := s.Check("c", []string{waits, left}); err != nil {
		t.Fatalf("a new picture was removed: %v", err)
	}
	s.now = func() time.Time { return time.Now().Add(unusedPictureAge + time.Minute) }
	if err := s.RemoveUnused(used); err != nil {
		t.Fatal(err)
	}
	if err := s.Check("c", []string{waits}); err != nil {
		t.Fatal(err)
	}
	if entries := pictureFiles(t, root); len(entries) != 1 {
		t.Fatalf("left %v", entries)
	}
}

func TestPicturesDoNotLeaveTheProject(t *testing.T) {
	s, root := pictureStore(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, statepath.Path(root, pictureFolder)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("c", pngPicture(t)); err == nil || strings.Contains(err.Error(), root) {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("%v, %v", entries, err)
	}

	// Nor does one that is replaced by a link.
	s, root = pictureStore(t)
	id := putPicture(t, s, "c")
	place := statepath.Path(root, pictureFolder, pictureFile(conversationKey("c"), id))
	putFile(t, outside, "x.png", string(pngPicture(t)))
	if err := errors.Join(os.Remove(place), os.Symlink(filepath.Join(outside, "x.png"), place)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read("c", []string{id}); !errors.Is(err, ErrPictureGone) {
		t.Fatal(err)
	}
}
