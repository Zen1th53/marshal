package architecture

import (
	"errors"
	"strconv"
	"strings"
)

// Around is what a place on the map can be handed to.
type Around struct {
	// Pointed takes a chosen place for the next message.
	Pointed func(conversation, name, text string) string
	// Say sends words about a place, by its name, to the Marshal, and tells why it did not. Said
	// are such talks, by place.
	Say  func(conversation, place, name, about, words string) (why string)
	Said func() any
	// Order gives work at a place to a worker. Nil: it is not offered.
	Order func(title, do string, who Builder) any
	// Leads is who answers in the open conversation; that one draws the map too.
	Leads func() Builder
}

// place names what was chosen, as the page knows it.
func (s Selection) place() string { return s.Kind + ":" + s.ID }

// hand points at a place and gives it on with the words of the user.
func (p *Page) hand(q request, order bool) any {
	words := strings.TrimSpace(q.Words)
	if words == "" {
		return refused(errors.New("Write first what you want."))
	}
	at, err := p.needs.Point(p.ctx, q.Selection, words)
	if err != nil {
		return p.failed(err)
	}
	if order {
		return p.around.Order(q.Name+": "+firstLine(words), at.Text+"\n\n"+words, p.builder(q))
	}
	if why := p.around.Say(q.Conversation, q.place(), q.Name, at.Text, words); why != "" {
		return refused(errors.New(why))
	}
	return fields{"status": "done"}
}

// leads needs mu not to be held.
func (p *Page) leads() Builder {
	if p.around.Leads == nil {
		return Builder{}
	}
	return p.around.Leads()
}

// builder is whom the user named for this work, or else for the part.
func (p *Page) builder(q request) Builder {
	if q.Engine != "" || q.Kind != SelectPart || p.needs.Builders == nil {
		return Builder{Engine: q.Engine}
	}
	all, _ := p.needs.Builders()
	return all[q.ID]
}

func firstLine(words string) string {
	first, _, _ := strings.Cut(words, "\n")
	if short := []rune(first); len(short) > 60 {
		return string(short[:59]) + "…"
	}
	return first
}

// logic makes the form in which the page draws the courses. What names a step
// that is not there is left out.
func logic(courses []Course) fields {
	layouts, labels, ends, actors, kinds := fields{}, fields{}, fields{}, fields{}, fields{}
	links := map[string][]string{}
	for n, c := range courses {
		if c.Name == "" || len(c.Steps) == 0 || layouts[c.Name] != nil {
			continue
		}
		own := func(id string) string { return "step-" + strconv.Itoa(n+1) + "-" + id }
		var ids []string
		names, lines := map[string]string{}, []layoutConn{}
		for _, s := range c.Steps {
			id := own(s.ID)
			if _, twice := names[id]; twice {
				continue
			}
			ids = append(ids, id)
			names[id], labels[id] = s.Name, s.Name
			if s.Who != "" {
				actors[id] = s.Who
			}
			if s.Kind != "" {
				kinds[id] = s.Kind
			}
		}
		for i, w := range c.Ways {
			from, to := own(w.From), own(w.To)
			if _, known := names[from]; !known {
				continue
			}
			if _, known := names[to]; !known {
				continue
			}
			id := "way-" + strconv.Itoa(n+1) + "-" + strconv.Itoa(i+1)
			lines = append(lines, layoutConn{id, from, to, w.When})
			ends[id] = []string{from, to}
		}
		layouts[c.Name] = layeredView(ids, lines, names)
		for _, part := range c.Parts {
			links[part] = append(links[part], c.Name)
		}
	}
	if len(layouts) == 0 {
		return nil
	}
	return fields{"layouts": layouts, "labels": labels, "ends": ends, "actors": actors, "kinds": kinds, "links": links}
}
