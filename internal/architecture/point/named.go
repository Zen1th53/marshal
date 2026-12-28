package point

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	near     = []string{"under", "below", "beneath", "in", "inside", "within"}
	folders  = []string{"folder", "branch", "directory"}
	making   = []string{"add", "create", "make", "grow", "start", "begin", "open"}
	articles = []string{"a", "an", "the"}
	// follows are words that can come after a name, and are none themselves.
	follows = []string{"with", "for", "under", "below", "beneath", "in", "inside", "within", "that", "which", "where", "to", "and", "as", "at", "on", "from", "by", "then", "of", "it", "holding", "containing"}

	folderName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

const (
	marks = "\"'`“”‘’«»()[]"
	stops = ".!?…"
	ends  = ",:;" + stops
)

// word is a word of a sentence without the marks around it. last says that the clause ends
// with it, stop that the sentence does, cut that the text breaks off there, perhaps in the word.
type word struct {
	text                    string
	quoted, last, stop, cut bool
}

func spoken(text string) []word {
	var out []word
	for _, field := range strings.Fields(text) {
		open := strings.TrimRight(field, ends+marks)
		bare := strings.ToLower(strings.TrimLeft(open, marks))
		if bare != "" {
			after := field[len(open):]
			out = append(out, word{bare, len(bare) < len(open), strings.ContainsAny(after, ends), strings.ContainsAny(after, stops), strings.HasPrefix(after, "…") || strings.HasPrefix(after, "...")})
		}
	}
	return out
}

func at(words []word, i int) word {
	if i < 0 || i >= len(words) {
		return word{last: true}
	}
	return words[i]
}

// place reads the place that a sentence names after a word such as "under": "price",
// "folder price", "the price folder", "the root". It gives "" when it is not named as one, as
// in "the web page", and the number of words read.
func place(words []word) (string, int) {
	i := 0
	the := slices.Contains(articles, at(words, i).text)
	if the {
		i++
	}
	if slices.Contains(folders, at(words, i).text) && !at(words, i).last {
		i++
		the = false
	}
	w := at(words, i)
	if w.text == "" || slices.Contains(follows, w.text) {
		return "", 0
	}
	if next := at(words, i+1); !w.last && slices.Contains(folders, next.text) {
		return w.text, i + 2
	}
	if the && w.text != "root" {
		return "", 0
	}
	return w.text, i + 1
}

// Asked finds the folder that a request wants made: its name, or "" when it is not given, and
// the place under which it is to be made, or "". Both are the user's words; whether they
// stand for anything in the project is not known here.
func Asked(text string) (name, under string) {
	words := spoken(text)
	for i, w := range words {
		before := at(words, i-1).text
		if before == "new" && at(words, i-2).text == "the" {
			continue // one that is there already
		}
		if !slices.Contains(folders, w.text) || w.last || before != "new" && !(slices.Contains(articles, before) && slices.Contains(making, at(words, i-2).text)) {
			continue
		}
		next, given := i+1, false
		if said := at(words, next); said.text == "called" || said.text == "named" {
			next, given = next+1, true
		}
		if n := at(words, next); !n.cut && folderName.MatchString(n.text) && !slices.Contains(follows, n.text) &&
			(given || n.quoted || n.last || slices.Contains(follows, at(words, next+1).text) || next+1 == len(words)) {
			name = n.text
			if next++; n.stop {
				next = len(words) // the next sentence is about something else
			}
		}
		if slices.Contains(near, at(words, next).text) {
			under, _ = place(words[next+1:])
		}
		if name == "" && under == "" {
			continue
		}
		for j := i - 1; under == "" && j >= 0 && !words[j].stop; j-- {
			if !slices.Contains(near, words[j].text) {
				continue
			}
			// Between the place and "new folder" stand only small words.
			said, n := place(words[j+1 : i])
			if j+1+n <= i && !slices.ContainsFunc(words[j+1+n:i], func(x word) bool {
				return !slices.Contains(articles, x.text) && !slices.Contains(making, x.text) && x.text != "new" && x.text != "please"
			}) {
				under = said
			}
		}
		return name, under
	}
	return "", ""
}

// Heading is the path of a folder with which a request begins, before a colon: "price/gift-wrap"
// of "price/gift-wrap: a fee". Only words such as "add a new folder" can stand before it. It is
// "" when the request begins in another way, as with the path of a file.
func Heading(text string) string {
	for _, field := range strings.Fields(text) {
		said := strings.TrimRight(field, ends+marks)
		folder := strings.ToLower(strings.TrimLeft(said, marks))
		if said == field && (folder == "new" || slices.Contains(making, folder) || slices.Contains(articles, folder) || slices.Contains(folders, folder)) {
			continue
		}
		folder = strings.TrimSuffix(strings.TrimPrefix(folder, "./"), "/")
		if !strings.Contains(field[len(said):], ":") || !strings.Contains(folder, "/") {
			return ""
		}
		for name := range strings.SplitSeq(folder, "/") {
			if !folderName.MatchString(name) {
				return ""
			}
		}
		return folder
	}
	return ""
}

// FilePaths are the paths of files that a request names, such as "src/orders/orders.go", as they
// are written there. A name without a folder is not one of them.
func FilePaths(text string) []string {
	var out []string
	for _, field := range strings.Fields(text) {
		file := strings.TrimSuffix(strings.TrimRight(strings.TrimLeft(field, marks), marks+ends), "'s")
		file = strings.TrimPrefix(strings.TrimRight(file, marks+ends), "./") // a path may begin with a dot
		if strings.Contains(file, "/") && !strings.Contains(file, "://") && fs.ValidPath(file) && len(path.Ext(file)) > 1 {
			out = append(out, file)
		}
	}
	return out
}

// Mentioned are the places that a request names as those where something is to be: "in price",
// "under orders", "in the price folder".
func Mentioned(text string) []string {
	words := spoken(text)
	var out []string
	for i, w := range words {
		if slices.Contains(near, w.text) && !w.last {
			if said, _ := place(words[i+1:]); said != "" {
				out = append(out, said)
			}
		}
	}
	return out
}
