package github

import (
	"reflect"
	"testing"
)

func TestBuildReviewers(t *testing.T) {
	ev := func(pairs ...string) []reviewEvent {
		var out []reviewEvent
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, reviewEvent{Login: pairs[i], State: pairs[i+1]})
		}
		return out
	}
	cases := []struct {
		name      string
		reviews   []reviewEvent
		requested []string
		want      []PRReviewer
	}{
		{"approved", ev("anna", "APPROVED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewApproved}}},
		{"later comment keeps the verdict", ev("anna", "CHANGES_REQUESTED", "anna", "COMMENTED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewChangesRequested}}},
		{"latest verdict wins", ev("anna", "CHANGES_REQUESTED", "anna", "APPROVED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewApproved}}},
		{"author replies are not reviews", ev("anna", "COMMENTED", "kamil", "COMMENTED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewCommented}}},
		{"dismissed verdict is reported", ev("anna", "APPROVED", "anna", "DISMISSED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewDismissed}}},
		{"dismissal outranks a comment", ev("anna", "DISMISSED", "anna", "COMMENTED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewDismissed}}},
		{"new verdict after a dismissal", ev("anna", "DISMISSED", "anna", "APPROVED"), nil,
			[]PRReviewer{{Login: "anna", State: ReviewApproved}}},
		{"pending draft is invisible", ev("anna", "PENDING"), nil, nil},
		{"re-requested keeps the verdict", ev("anna", "CHANGES_REQUESTED"), []string{"anna", "piotr"},
			[]PRReviewer{{Login: "anna", State: ReviewChangesRequested, Waiting: true}, {Login: "piotr", Waiting: true}}},
		{"order of first review", ev("piotr", "COMMENTED", "anna", "APPROVED"), nil,
			[]PRReviewer{{Login: "piotr", State: ReviewCommented}, {Login: "anna", State: ReviewApproved}}},
		{"empty logins are skipped", ev("", "APPROVED"), []string{""}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := buildReviewers("kamil", c.reviews, c.requested)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
