package tasks

import "slices"

const reviewsShown = 20

// keptReviews are the kept reviews of changes outside a run that no job of this
// window shows already. It needs mu.
func (p *Page) keptReviews() []OwnReview {
	out := []OwnReview{}
	for _, r := range p.reviews[:min(len(p.reviews), reviewsShown)] {
		shown := slices.ContainsFunc(p.jobs, func(j *job) bool {
			return j.own == r.ID && j.state == "done" && !r.Review.At.Before(j.started) && !r.Review.At.After(j.ended)
		})
		if !shown {
			r.Review.Findings = append([]Finding{}, r.Review.Findings...)
			out = append(out, r)
		}
	}
	return out
}
