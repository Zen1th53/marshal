package app

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
)

const (
	// MessagePictureBytes is the largest picture. A provider can take less.
	MessagePictureBytes = 10 << 20
	// MessagePictures is how many pictures one message carries.
	MessagePictures = 8

	// Pictures of messages that wait add up, so a conversation and the project
	// have a limit too.
	conversationPictures = 40
	projectPictureBytes  = 256 << 20

	// unusedPictureAge is how long a picture without a message stays: the owner
	// may still be writing it.
	unusedPictureAge = 24 * time.Hour

	pictureFolder   = "attachments"
	pictureUnsaved  = "new-"
	pictureIDLetter = 32
)

var (
	// ErrPictureType refuses everything but PNG, JPEG, GIF and WebP.
	ErrPictureType = errors.New("this is not a PNG, JPEG, GIF or WebP picture")
	// ErrPictureSize refuses a picture over MessagePictureBytes.
	ErrPictureSize = fmt.Errorf("the picture is larger than %d MB", MessagePictureBytes>>20)
	// ErrPictureCount refuses a message with more than MessagePictures.
	ErrPictureCount = fmt.Errorf("a message can carry %d pictures", MessagePictures)
	// ErrPictureRoom means that too many pictures wait to be sent.
	ErrPictureRoom = errors.New("too many pictures wait to be sent; send or remove some first")
	// ErrPictureGone means that this conversation has no such picture. A message
	// must not be sent without a picture that belongs to it.
	ErrPictureGone = errors.New("a picture of this message is no longer there; add it again")
)

// MessagePicture is a picture that waits to be sent. Type is its media type,
// read from the picture itself.
type MessagePicture struct {
	ID   string
	Type string
	Data []byte
}

// PictureStore keeps pasted pictures until their message is sent. They are files
// in Marshal's folder, because a message that waits outlives the host. The
// caller removes them once the provider has the message; a message that was
// refused, or whose fate is unknown, still needs them.
//
// One store serves a project. It is safe for concurrent use.
type PictureStore struct {
	state string
	now   func() time.Time
	mu    sync.Mutex
}

// NewPictureStore keeps the pictures of the project at root.
func NewPictureStore(root string) *PictureStore {
	return &PictureStore{state: statepath.Path(root), now: time.Now}
}

// Put keeps a picture for a conversation and returns it without its data.
func (s *PictureStore) Put(conversation string, data []byte) (MessagePicture, error) {
	if conversation == "" {
		return MessagePicture{}, errors.New("a picture needs a conversation")
	}
	if len(data) > MessagePictureBytes {
		return MessagePicture{}, ErrPictureSize
	}
	kind, ok := pictureType(data)
	if !ok {
		return MessagePicture{}, ErrPictureType
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	folder, err := s.open(true)
	if err != nil {
		return MessagePicture{}, err
	}
	defer folder.Close()
	kept, err := keptPictures(folder)
	if err != nil {
		return MessagePicture{}, err
	}
	key := conversationKey(conversation)
	count, size := 0, int64(len(data))
	for _, picture := range kept {
		size += picture.size
		if picture.conversation == key {
			count++
		}
	}
	if count >= conversationPictures || size > projectPictureBytes {
		return MessagePicture{}, ErrPictureRoom
	}
	id := make([]byte, pictureIDLetter/2)
	_, _ = rand.Read(id)
	picture := MessagePicture{ID: hex.EncodeToString(id), Type: kind}
	if err := savePicture(folder, pictureFile(key, picture.ID), data); err != nil {
		return MessagePicture{}, withoutPath(err)
	}
	return picture, nil
}

// Check reports whether a message can carry these pictures of its conversation.
// It is for the moment the message is accepted, before it waits.
func (s *PictureStore) Check(conversation string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.each(conversation, ids, func(*os.Root, string, string) error { return nil })
}

// Read returns the pictures of a message in the given order. All of them are
// still there afterwards. When one is gone it returns none.
func (s *PictureStore) Read(conversation string, ids []string) ([]MessagePicture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pictures := make([]MessagePicture, 0, min(len(ids), MessagePictures))
	err := s.each(conversation, ids, func(folder *os.Root, id, name string) error {
		data, err := readPicture(folder, name)
		if err != nil {
			return err
		}
		kind, ok := pictureType(data)
		if !ok {
			return ErrPictureGone
		}
		pictures = append(pictures, MessagePicture{ID: id, Type: kind, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pictures, nil
}

// Remove deletes pictures: their message was sent or taken back, or the owner
// removed them from it. One that is already gone is no error.
func (s *PictureStore) Remove(conversation string, ids ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	folder, err := s.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer folder.Close()
	var failed error
	for _, id := range ids {
		if !validPictureID(id) {
			continue
		}
		if err := folder.Remove(pictureFile(conversationKey(conversation), id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, withoutPath(err))
		}
	}
	return failed
}

// RemoveUnused deletes what no message uses and what is older than a day. used
// has the pictures of every message that is not closed, by conversation. A host
// calls it when it starts: the one before may have ended between sending a
// message and removing its pictures.
func (s *PictureStore) RemoveUnused(used map[string][]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	folder, err := s.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer folder.Close()
	needed := map[string]bool{}
	for conversation, ids := range used {
		for _, id := range ids {
			needed[pictureFile(conversationKey(conversation), id)] = true
		}
	}
	kept, err := keptPictures(folder)
	if err != nil {
		return err
	}
	var failed error
	for _, picture := range kept {
		if needed[picture.name] || s.now().Sub(picture.at) < unusedPictureAge {
			continue
		}
		if err := folder.Remove(picture.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, withoutPath(err))
		}
	}
	return failed
}

func (s *PictureStore) each(conversation string, ids []string, do func(folder *os.Root, id, name string) error) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > MessagePictures {
		return ErrPictureCount
	}
	folder, err := s.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrPictureGone
	}
	if err != nil {
		return err
	}
	defer folder.Close()
	for _, id := range ids {
		if !validPictureID(id) {
			return ErrPictureGone
		}
		name := pictureFile(conversationKey(conversation), id)
		info, err := folder.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			return ErrPictureGone
		}
		if err == nil {
			err = do(folder, id, name)
		}
		if err != nil {
			return withoutPath(err)
		}
	}
	return nil
}

// open refuses a folder that is a link: pictures would leave the project.
func (s *PictureStore) open(create bool) (*os.Root, error) {
	state, err := os.OpenRoot(s.state)
	if err != nil {
		return nil, withoutPath(err)
	}
	defer state.Close()
	if create {
		if err := state.Mkdir(pictureFolder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, withoutPath(err)
		}
	}
	info, err := state.Lstat(pictureFolder)
	if err != nil {
		return nil, withoutPath(err)
	}
	if !info.IsDir() {
		return nil, errors.New("the place for pictures is not a folder")
	}
	folder, err := state.OpenRoot(pictureFolder)
	return folder, withoutPath(err)
}

type keptPicture struct {
	name, conversation string
	size               int64
	at                 time.Time
}

// keptPictures lists every file, so that a picture whose saving was cut off
// counts and is removed too.
func keptPictures(folder *os.Root) ([]keptPicture, error) {
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return nil, withoutPath(err)
	}
	var kept []keptPicture
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, withoutPath(err)
		}
		conversation, _, _ := strings.Cut(entry.Name(), "-")
		kept = append(kept, keptPicture{entry.Name(), conversation, info.Size(), info.ModTime()})
	}
	return kept, nil
}

// savePicture gives the file its name only when it is complete.
func savePicture(folder *os.Root, name string, data []byte) error {
	unsaved := pictureUnsaved + name
	file, err := folder.OpenFile(unsaved, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = folder.Rename(unsaved, name)
	}
	if err != nil {
		_ = folder.Remove(unsaved)
	}
	return err
}

func readPicture(folder *os.Root, name string) ([]byte, error) {
	file, err := folder.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MessagePictureBytes+1))
	if err == nil && len(data) > MessagePictureBytes {
		err = ErrPictureSize
	}
	return data, err
}

func pictureFile(key, id string) string { return key + "-" + id }

// conversationKey stands for a conversation in a file name.
func conversationKey(conversation string) string {
	sum := sha256.Sum256([]byte(conversation))
	return hex.EncodeToString(sum[:16])
}

func validPictureID(id string) bool {
	if len(id) != pictureIDLetter {
		return false
	}
	return strings.Trim(id, "0123456789abcdef") == ""
}

// pictureType reads the type from the data. What a sender says about it does not
// count.
func pictureType(data []byte) (string, bool) {
	kind := http.DetectContentType(data)
	switch kind {
	case "image/png", "image/jpeg", "image/gif":
		_, _, err := image.DecodeConfig(bytes.NewReader(data))
		return kind, err == nil
	case "image/webp":
		return kind, true
	}
	return "", false
}
