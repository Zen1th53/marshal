package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// StatePermissions is what a walk of Marshal's state folder found: the
// entries other users could read, write or enter. Every reader below the
// folder (the knowledge index, the architecture review, the MCP briefing
// that carries a token) refuses an entry with any group or other bit, so one
// loose entry anywhere is enough to break them.
type StatePermissions struct {
	// Loose are entries open to others that are the owner's own and safe to
	// tighten, relative to the state folder ("." is the folder itself).
	Loose []string
	// Left are entries open to others that are never changed: owned by
	// another user, a hard-linked file that may also live outside the
	// folder, or an entry that could not be read or changed.
	Left []string
	// LeftWritable reports that an entry in Left is writable by group or
	// others.
	LeftWritable bool
	// Incomplete lists what the walk could not inspect, relative to the
	// state folder: a folder it could not open or read, a folder below the
	// depth limit, or "…" for entries past the entry limit. Nothing is
	// known about those, so the report cannot say every entry is private.
	Incomplete []string
	// FolderMode is the state folder's own permission bits as found.
	FolderMode os.FileMode
	// Writable are entries group or others can still write that the walk
	// keeps as they are: inside checkpoints, whose integrity digest covers
	// each file's mode, or another account's entry there. Left entries
	// writable by others set LeftWritable instead.
	Writable []string
	// Fixed reports that Loose was tightened to owner-only. A report-only
	// walk (InspectStatePermissions) never sets it.
	Fixed bool
	// Exposed reports that the state folder itself let other users in, or
	// that an entry inside it was writable by group or others, as a
	// recursive chmod leaves it even after the folder alone was closed
	// again. Otherwise nobody else could reach a loose entry: Marshal
	// creates some folders with the usual 0755, and tightening those is
	// housekeeping for the readers, not a repair of an exposure.
	Exposed bool
}

// Changed reports whether the walk tightened anything.
func (p StatePermissions) Changed() bool { return p.Fixed && len(p.Loose) > 0 }

// stateWalkMaxDepth and stateWalkMaxEntries bound the walk; Marshal's own
// tree is a few levels deep and a few hundred entries.
const stateWalkMaxDepth = 32

// stateWalkMaxEntries is a variable so tests can reach it.
var stateWalkMaxEntries = 200_000

// RestoreStatePermissions tightens the owned state folder and everything in
// it to owner-only. It reports whether anything changed.
func RestoreStatePermissions(path string) (changed bool, err error) {
	report, err := RepairStatePermissions(path)
	return report.Changed(), err
}

// RepairStatePermissions walks the owned state folder and makes every entry
// the owner owns private: folders 0700, files and sockets lose their group
// and other bits (a read-only file stays read-only). It never follows a
// symbolic link, never changes another user's entry or a hard-linked file,
// and never opens a file below the folder, so SQLite's locks are never
// released. The SQLite state files at the folder's root are refused
// outright when they are not the owner's own plain files, as the open
// refuses them.
func RepairStatePermissions(path string) (StatePermissions, error) {
	return walkStatePermissions(path, true)
}

// InspectStatePermissions is RepairStatePermissions without changing
// anything: Loose lists what a repair would tighten.
func InspectStatePermissions(path string) (StatePermissions, error) {
	return walkStatePermissions(path, false)
}

type stateWalk struct {
	uid     uint32
	fix     bool
	entries int
	// kept counts the entries keptFolder looked at, apart from entries.
	kept   int
	report StatePermissions
}

// keptWalkMaxEntries bounds keptFolder: past it the checkouts are not
// looked through further, and the report does not call that incomplete
// (what matters there, a recursive chmod, shows in the first entries).
var keptWalkMaxEntries = 50_000

func walkStatePermissions(path string, fix bool) (StatePermissions, error) {
	path = filepath.Clean(path)
	info, err := os.Lstat(path)
	if err != nil {
		return StatePermissions{}, err
	}
	uid := uint32(os.Geteuid())
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != uid {
		return StatePermissions{}, errLocalOwnerRefused
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return StatePermissions{}, fmt.Errorf("open Marshal's state folder: %w", err)
	}
	dir := os.NewFile(uintptr(fd), path)
	defer dir.Close()
	current, err := dir.Stat()
	if err != nil {
		return StatePermissions{}, err
	}
	stat, ok = current.Sys().(*syscall.Stat_t)
	if !ok || !os.SameFile(info, current) || stat.Uid != uid {
		return StatePermissions{}, errLocalOwnerRefused
	}
	walk := &stateWalk{uid: uid, fix: fix}
	walk.report.Fixed = fix
	walk.report.FolderMode = current.Mode().Perm()
	// The folder is exactly 0700: open to nobody else, and usable by its
	// owner (a folder without its owner bits breaks Marshal as surely).
	if mode := current.Mode().Perm(); mode != 0o700 {
		if fix {
			if err := dir.Chmod(0o700); err != nil {
				return walk.report, &StateFolderModeError{Path: path, Mode: mode}
			}
		}
		walk.report.Loose = append(walk.report.Loose, ".")
		walk.report.Exposed = walk.report.Exposed || mode&0o077 != 0
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return walk.report, err
	}
	for _, name := range names {
		if walk.entries >= stateWalkMaxEntries {
			walk.incomplete("…")
			break
		}
		if strings.HasPrefix(name, "state.db") {
			loose, err := walk.stateFile(fd, name)
			if err != nil {
				return walk.report, fmt.Errorf("could not secure Marshal's state file %s: %w", name, err)
			}
			if loose {
				walk.report.Loose = append(walk.report.Loose, name)
			}
			continue
		}
		walk.entry(fd, name, name, 1)
	}
	return walk.report, nil
}

// stateFile handles one of the canonical SQLite files: anything but the
// owner's own plain, singly linked file is refused, as the open refuses it.
func (w *stateWalk) stateFile(dir int, name string) (loose bool, err error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		// SQLite can remove a journal or sidecar after the directory read.
		return false, ignoreMissingStateFile(err)
	}
	if err := checkStateFileOwner(&stat, w.uid); err != nil {
		if !w.fix {
			// The report names it; the open refuses it.
			if uint32(stat.Mode)&0o077 != 0 {
				w.left(name, &stat)
			}
			return false, nil
		}
		return false, err
	}
	if uint32(stat.Mode)&0o077 == 0 {
		return false, nil
	}
	w.othersWrite(&stat)
	if !w.fix {
		return true, nil
	}
	// Avoid opening the database: closing a separate descriptor can release
	// SQLite's process-wide file locks. Older kernels lack no-follow chmod.
	err = unix.Fchmodat(dir, name, 0o600, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.EOPNOTSUPP) {
		err = chmodStateFileDescriptor(dir, name, w.uid)
	}
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

// entry walks one entry below the state folder. dir is its parent, already
// checked and (when repairing) already private, so no other user can swap
// the entry between the checks and the change.
func (w *stateWalk) entry(dir int, name, rel string, depth int) {
	w.entries++
	if w.entries > stateWalkMaxEntries {
		w.incomplete("…")
		return
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(dir, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if !errors.Is(err, unix.ENOENT) {
			w.left(rel, nil)
		}
		return
	}
	kind := uint32(stat.Mode) & unix.S_IFMT
	switch kind {
	case unix.S_IFDIR, unix.S_IFREG, unix.S_IFSOCK:
	default:
		// A symbolic link is never followed and its own mode means
		// nothing; FIFOs and devices are not Marshal's state.
		return
	}
	loose := uint32(stat.Mode)&0o077 != 0
	if stat.Uid != w.uid {
		// Another user's entry is never changed, nor walked into.
		if loose {
			w.left(rel, &stat)
		}
		return
	}
	if kind == unix.S_IFDIR {
		w.directory(dir, name, rel, depth, &stat, loose)
		return
	}
	if !loose {
		return
	}
	if kind == unix.S_IFREG && stat.Nlink != 1 {
		// A hard link may be a file outside the folder: changing it here
		// would change it there too.
		w.left(rel, &stat)
		return
	}
	if w.fix && w.chmodEntry(dir, name, &stat) != nil {
		w.left(rel, &stat)
		return
	}
	w.othersWrite(&stat)
	w.report.Loose = append(w.report.Loose, rel)
}

// left records an entry open to others that the walk does not change; stat
// is nil when it could not be read.
func (w *stateWalk) left(rel string, stat *unix.Stat_t) {
	w.report.Left = append(w.report.Left, rel)
	if stat != nil && uint32(stat.Mode)&0o022 != 0 {
		w.report.LeftWritable = true
	}
}

// incomplete records what the walk did not inspect, once each.
func (w *stateWalk) incomplete(rel string) {
	if !slices.Contains(w.report.Incomplete, rel) {
		w.report.Incomplete = append(w.report.Incomplete, rel)
	}
}

// othersWrite marks the report exposed when a loose entry was writable by
// group or others: no mode Marshal creates is, a recursive chmod is.
func (w *stateWalk) othersWrite(stat *unix.Stat_t) {
	if uint32(stat.Mode)&0o022 != 0 {
		w.report.Exposed = true
	}
}

// keptModeFolders are the top-level state folders that are tightened but not
// walked: what they hold keeps the modes it has on purpose. worktrees and
// branches are Git checkouts of the project's own files, whose modes reach
// the project when a task is merged; checkpoints are snapshots whose
// integrity digest covers each file's mode, so a rollback restores it. The
// folder itself becomes 0700, so nobody else can reach inside.
var keptModeFolders = []string{"worktrees", "branches", "checkpoints"}

// directory tightens one folder through its own descriptor, then walks it,
// except a keptModeFolders folder, which is tightened only.
func (w *stateWalk) directory(parent int, name, rel string, depth int, stat *unix.Stat_t, loose bool) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		switch {
		case errors.Is(err, unix.ENOENT):
		case loose:
			w.left(rel, stat)
		default:
			// A private folder the owner cannot open: what it holds was
			// never seen.
			w.incomplete(rel)
		}
		return
	}
	dir := os.NewFile(uintptr(fd), rel)
	defer dir.Close()
	var opened unix.Stat_t
	if err := unix.Fstat(fd, &opened); err != nil || opened.Dev != stat.Dev || opened.Ino != stat.Ino || opened.Uid != w.uid {
		if loose {
			w.left(rel, stat)
		} else {
			w.incomplete(rel)
		}
		return
	}
	if loose {
		if w.fix {
			if err := unix.Fchmod(fd, 0o700); err != nil {
				w.left(rel, stat)
				return
			}
		}
		w.othersWrite(stat)
		w.report.Loose = append(w.report.Loose, rel)
	}
	if depth == 1 && slices.Contains(keptModeFolders, name) {
		// Their modes stay, but nothing in them may be writable by others:
		// Git keeps no write bits, so in worktrees and branches a repair
		// clears them; a checkpoint's digest covers its modes, so there
		// they are only named.
		w.keptFolder(dir, rel, depth, name != "checkpoints")
		return
	}
	if depth >= stateWalkMaxDepth {
		w.incomplete(rel)
		return
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		w.incomplete(rel)
		return
	}
	for _, child := range names {
		w.entry(fd, child, rel+"/"+child, depth+1)
	}
}

// keptFolder walks a keptModeFolders folder for entries group or others can
// write. With clear (worktrees, branches) a repair takes those write bits
// off the owner's own folders and singly linked files and keeps every other
// bit; an entry it cannot or may not change (another account's, a
// hard-linked file, a checkpoint's) is named in Writable. Links are never
// followed. It stops quietly at its own bound (keptWalkMaxEntries).
func (w *stateWalk) keptFolder(dir *os.File, rel string, depth int, clear bool) {
	if depth >= stateWalkMaxDepth {
		return
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	fd := int(dir.Fd())
	for _, name := range names {
		w.kept++
		if w.kept > keptWalkMaxEntries {
			return
		}
		child := rel + "/" + name
		var stat unix.Stat_t
		if err := unix.Fstatat(fd, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		kind := uint32(stat.Mode) & unix.S_IFMT
		if kind != unix.S_IFDIR && kind != unix.S_IFREG && kind != unix.S_IFSOCK {
			continue
		}
		own := stat.Uid == w.uid
		if uint32(stat.Mode)&0o022 != 0 {
			switch {
			case !clear || !own || kind == unix.S_IFREG && stat.Nlink != 1:
				w.report.Writable = append(w.report.Writable, child)
			case !w.fix:
				w.othersWrite(&stat)
				w.report.Loose = append(w.report.Loose, child)
			case w.chmodEntryMode(fd, name, &stat, uint32(stat.Mode)&0o7777&^0o022) == nil:
				w.othersWrite(&stat)
				w.report.Loose = append(w.report.Loose, child)
			default:
				w.report.Writable = append(w.report.Writable, child)
			}
		}
		if kind != unix.S_IFDIR || !own {
			continue
		}
		sub, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		subDir := os.NewFile(uintptr(sub), child)
		var opened unix.Stat_t
		if err := unix.Fstat(sub, &opened); err != nil || opened.Dev != stat.Dev || opened.Ino != stat.Ino {
			subDir.Close()
			continue
		}
		w.keptFolder(subDir, child, depth+1, clear)
		subDir.Close()
	}
}

// chmodEntry clears the group and other bits of a file without following a
// link; a socket becomes 0600, the one mode its clients accept (a socket a
// recursive chmod left 0777 would otherwise stay 0700).
func (w *stateWalk) chmodEntry(dir int, name string, stat *unix.Stat_t) error {
	mode := uint32(stat.Mode) & 0o7777 &^ 0o077
	if uint32(stat.Mode)&unix.S_IFMT == unix.S_IFSOCK {
		mode = 0o600
	}
	return w.chmodEntryMode(dir, name, stat, mode)
}

// fchmodatNoFollow is the kernel's no-follow chmod; a test replaces it to
// stand in for a kernel that has none.
var fchmodatNoFollow = func(dir int, name string, mode uint32) error {
	return unix.Fchmodat(dir, name, mode, unix.AT_SYMLINK_NOFOLLOW)
}

// chmodEntryMode sets mode on the entry stat describes, as chmodEntry does.
// Where the kernel has no no-follow chmod (Linux before 6.6), the entry is
// opened without following a link and changed through that descriptor, only
// when the opened entry is still the one stat describes. It is never changed
// by name: a checkout below worktrees or branches is written by workers, and
// an entry swapped for a link between the check and a by-name chmod would
// change the file the link points to, outside the folder.
func (w *stateWalk) chmodEntryMode(dir int, name string, stat *unix.Stat_t, mode uint32) error {
	err := fchmodatNoFollow(dir, name, mode)
	if errors.Is(err, unix.EOPNOTSUPP) {
		err = chmodEntryDescriptor(dir, name, stat, mode, w.uid)
	}
	return ignoreMissingStateFile(err)
}

// chmodEntryDescriptor changes the mode of the entry stat describes through
// a descriptor opened without following a link. An entry that is no longer
// that one (another inode, kind or owner, a file that gained a hard link, a
// link put in its place) is refused and left as it is.
func chmodEntryDescriptor(dir int, name string, stat *unix.Stat_t, mode, uid uint32) error {
	same := func(fd int) error {
		var opened unix.Stat_t
		if err := unix.Fstat(fd, &opened); err != nil {
			return err
		}
		kind := uint32(opened.Mode) & unix.S_IFMT
		if opened.Dev != stat.Dev || opened.Ino != stat.Ino || kind != uint32(stat.Mode)&unix.S_IFMT || opened.Uid != uid || kind == unix.S_IFREG && opened.Nlink != 1 {
			return errLocalOwnerRefused
		}
		return nil
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err == nil {
		defer unix.Close(fd)
		if err := same(fd); err != nil {
			return err
		}
		return unix.Fchmod(fd, mode)
	}
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) {
		// A link stands where the entry was.
		return errLocalOwnerRefused
	}
	if errors.Is(err, unix.ENOENT) {
		return err
	}
	// A socket, or a file its owner cannot read, cannot be opened for
	// reading: the platform's path descriptor, where there is one.
	return chmodPathDescriptor(dir, name, mode, same)
}

func chmodStateFileDescriptor(dir int, name string, uid uint32) error {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if err := checkStateFileOwner(&stat, uid); err != nil {
		return err
	}
	return unix.Fchmod(fd, 0o600)
}

func checkStateFileOwner(stat *unix.Stat_t, uid uint32) error {
	if uint32(stat.Mode)&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Uid != uid {
		return errLocalOwnerRefused
	}
	return nil
}

func ignoreMissingStateFile(err error) error {
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// Notice is the plain line a repair or an inspection is reported with, ""
// when there is nothing to say. dirName names the folder (".marshal").
func (p StatePermissions) Notice(dirName string) string {
	var parts []string
	if n := len(p.Loose); n > 0 {
		names := statePermissionNames(dirName, p.Loose)
		switch {
		case p.Fixed && p.Exposed && p.Loose[0] == ".":
			parts = append(parts, fmt.Sprintf("Marshal's state folder was readable by others; restored %s to owner-only: %s.", countEntries(n), names))
		case p.Fixed && p.Exposed:
			parts = append(parts, fmt.Sprintf("Marshal's state folder held entries open to others; restored %s to owner-only: %s.", countEntries(n), names))
		case p.Fixed:
			// The folder was private: nothing was open to anyone, so there
			// is nothing to tell.
		case p.Exposed:
			parts = append(parts, fmt.Sprintf("%s in Marshal's state folder %s open to other users: %s.", capitalize(countEntries(n)), pick(n, "is", "are"), names))
		case p.Loose[0] == "." && n == 1:
			parts = append(parts, fmt.Sprintf("Marshal's state folder %s has mode %04o, not 0700.", dirName, p.FolderMode))
		case p.Loose[0] == ".":
			parts = append(parts, fmt.Sprintf("Marshal's state folder %s has mode %04o, not 0700; %s inside %s wider than owner-only: %s.", dirName, p.FolderMode,
				countEntries(n-1), pick(n-1, "is", "are"), statePermissionNames(dirName, p.Loose[1:])))
		default:
			parts = append(parts, fmt.Sprintf("%s inside Marshal's state folder %s wider than owner-only, but the folder is private, so no other user can reach %s: %s.",
				capitalize(countEntries(n)), pick(n, "is", "are"), pick(n, "it", "them"), names))
		}
	}
	if n := len(p.Left); n > 0 {
		parts = append(parts, fmt.Sprintf("Left %s open to others that Marshal does not change (another account's, hard-linked or unreadable): %s. Look at each yourself (ls -l in .marshal): one another account owns (from an earlier sudo run) needs your account as its owner again and no group or other permissions; anything else you can remove, as Marshal recreates what it needs.",
			countEntries(n), statePermissionNames(dirName, p.Left)))
	}
	if n := len(p.Writable); n > 0 {
		parts = append(parts, fmt.Sprintf("Still writable by group or others, and kept as %s (a checkpoint's digest covers each file's mode, a hard link may be a file outside the folder, or another account owns %s): %s. Remove a checkpoint you no longer need, or give it back to your account; the state folder itself is private, so no other user can reach %s.",
			pick(n, "it is", "they are"), pick(n, "it", "them"), countEntries(n)+": "+statePermissionNames(dirName, p.Writable), pick(n, "it", "them")))
	}
	if n := len(p.Incomplete); n > 0 {
		parts = append(parts, fmt.Sprintf("Could not inspect %s: %s.", pick(n, "this part of the folder", "these parts of the folder"), statePermissionNames(dirName, p.Incomplete)))
	}
	return strings.Join(parts, " ")
}

// statePermissionNames lists up to four entries under dirName, then how
// many more. Each name is safe to print (stateEntryName).
func statePermissionNames(dirName string, rel []string) string {
	const shown = 4
	names := make([]string, 0, shown+1)
	for i, r := range rel {
		if i == shown {
			names = append(names, fmt.Sprintf("and %d more", len(rel)-shown))
			break
		}
		if r == "." {
			names = append(names, stateEntryName(dirName))
		} else {
			names = append(names, stateEntryName(dirName+"/"+r))
		}
	}
	return strings.Join(names, ", ")
}

// stateEntryNameMax caps a printed entry name, in runes.
const stateEntryNameMax = 120

// stateEntryName is a file name found in the state folder as the notice
// prints it to the owner's terminal and to marshal doctor: anything in
// .marshal may name a file (the Marshal chat writes in two of its folders),
// so a name is cut to stateEntryNameMax runes and, when it holds a space, a
// quote, a control or format character (a terminal escape, a carriage
// return, a direction override) or bytes that are not UTF-8, printed as a
// Go-quoted string whose escapes show those bytes instead of sending them.
func stateEntryName(name string) string {
	cut := ""
	if utf8.RuneCountInString(name) > stateEntryNameMax {
		n := 0
		for i := range name {
			if n == stateEntryNameMax {
				name = name[:i]
				break
			}
			n++
		}
		cut = "…"
	}
	plain := utf8.ValidString(name)
	for _, r := range name {
		if !plain {
			break
		}
		if r == ' ' || r == '"' || r == '\\' || r == '\'' || !strconv.IsGraphic(r) || unicode.Is(unicode.Cf, r) {
			plain = false
		}
	}
	if !plain {
		name = strconv.Quote(name)
	}
	return name + cut
}

func countEntries(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// capitalize upper-cases the first letter of an ASCII phrase.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
