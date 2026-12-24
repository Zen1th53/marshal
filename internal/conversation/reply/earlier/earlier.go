package earlier

import (
	"strings"
	"unicode/utf8"
)

const (
	heading = "This conversation began before you joined it. What was said so far, oldest first, so that you can go on from there:"
	omitted = "[The middle of the conversation was left out here.]"
	cut     = "\n[... a part was left out here ...]\n"

	user    = "The user said:\n"
	marshal = "The Marshal replied:\n"

	between = "\n\n"
	// least is the smallest rest of the room that is worth a piece of a turn.
	least = 500
)

// Turn is what was said in one turn. Either side may be empty.
type Turn struct {
	User  string
	Reply string
}

// Tell writes the turns, oldest first, in at most limit characters. When they do
// not fit it keeps the first user message and the most recent turns, and says
// in one line between them that the middle was left out; all is then false. It
// returns "" when nothing was said.
func Tell(turns []Turn, limit int) (text string, all bool) {
	var said []Turn
	for _, t := range turns {
		if t.User != "" || t.Reply != "" {
			said = append(said, t)
		}
	}
	if len(said) == 0 {
		return "", true
	}
	blocks := []string{heading}
	for _, t := range said {
		blocks = append(blocks, write(t))
	}
	if whole := strings.Join(blocks, between); size(whole) <= limit {
		return whole, true
	}

	// The first message may take a quarter, so that it never crowds out the rest.
	first := write(shorten(Turn{User: said[0].User}, limit/4))
	said[0].User = ""
	room := limit - size(heading+between+first+between+omitted)
	var recent []string // newest first
	i := len(said) - 1
	for ; i >= 0; i-- {
		block := write(said[i])
		if block == "" { // the first turn had no reply
			continue
		}
		fits := size(between+block) <= room
		if !fits {
			if room < least {
				break
			}
			block = write(shorten(said[i], room-size(between)))
		}
		recent = append(recent, block)
		room -= size(between + block)
		if !fits {
			i--
			break
		}
	}

	blocks = []string{heading}
	if first != "" {
		blocks = append(blocks, first)
	}
	if i > 0 || i == 0 && said[0].Reply != "" {
		blocks = append(blocks, omitted)
	}
	for n := len(recent) - 1; n >= 0; n-- {
		blocks = append(blocks, recent[n])
	}
	return strings.Join(blocks, between), false
}

func write(t Turn) string {
	var sides []string
	if t.User != "" {
		sides = append(sides, user+t.User)
	}
	if t.Reply != "" {
		sides = append(sides, marshal+t.Reply)
	}
	return strings.Join(sides, between)
}

// shorten cuts the texts of a turn so that write needs at most limit
// characters. A short side leaves its share to the other.
func shorten(t Turn, limit int) Turn {
	limit -= size(user + between + marshal)
	half := limit / 2
	switch {
	case size(t.User) <= half:
		t.Reply = cutMiddle(t.Reply, limit-size(t.User))
	case size(t.Reply) <= half:
		t.User = cutMiddle(t.User, limit-size(t.Reply))
	default:
		t.User, t.Reply = cutMiddle(t.User, half), cutMiddle(t.Reply, half)
	}
	return t
}

// cutMiddle keeps the beginning and the end of a text.
func cutMiddle(text string, limit int) string {
	all := []rune(text)
	if len(all) <= limit {
		return text
	}
	keep := (limit - size(cut)) / 2
	return string(all[:keep]) + cut + string(all[len(all)-keep:])
}

func size(text string) int { return utf8.RuneCountInString(text) }
