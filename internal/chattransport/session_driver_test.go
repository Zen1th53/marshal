package chattransport

import (
	"context"
	"errors"
	"testing"
)

func TestCheckAnswers(t *testing.T) {
	questions := []Question{
		{ID: "colour", Options: []QuestionOption{{Label: "Red"}, {Label: "Blue"}}},
		{ID: "extras", Options: []QuestionOption{{Label: "A"}, {Label: "B"}}, Multiple: true, FreeText: true},
	}
	for name, c := range map[string]struct {
		answers []Answer
		ok      bool
	}{
		"fits":                 {[]Answer{{"extras", []string{"A", "my own"}}, {"colour", []string{"Red"}}}, true},
		"one is missing":       {[]Answer{{"colour", []string{"Red"}}}, false},
		"one is there twice":   {[]Answer{{"colour", []string{"Red"}}, {"colour", []string{"Red"}}}, false},
		"not offered":          {[]Answer{{"colour", []string{"Green"}}, {"extras", []string{"A"}}}, false},
		"two of one":           {[]Answer{{"colour", []string{"Red", "Blue"}}, {"extras", []string{"A"}}}, false},
		"empty":                {[]Answer{{"colour", nil}, {"extras", []string{"A"}}}, false},
		"empty words":          {[]Answer{{"colour", []string{"Red"}}, {"extras", []string{" "}}}, false},
		"nothing was answered": {nil, false},
	} {
		err := CheckAnswers(questions, c.answers)
		if c.ok != (err == nil) || err != nil && (!errors.Is(err, ErrRefused) || !errors.Is(err, ErrBadAnswer)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if CheckAnswers(nil, nil) == nil {
		t.Error("a request without questions took answers")
	}
}

func TestAnswerQuestionsNeedsADriverThatTakesThem(t *testing.T) {
	err := AnswerQuestions(context.Background(), nil, PermissionAsk{}, nil)
	if !errors.Is(err, ErrRefused) || !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}
