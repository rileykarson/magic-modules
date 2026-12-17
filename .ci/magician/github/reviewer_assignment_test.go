/*
* Copyright 2023 Google LLC. All Rights Reserved.
*
* Licensed under the Apache License, Version 2.0 (the "License");
* you may not use this file except in compliance with the License.
* You may obtain a copy of the License at
*
*     http://www.apache.org/licenses/LICENSE-2.0
*
* Unless required by applicable law or agreed to in writing, software
* distributed under the License is distributed on an "AS IS" BASIS,
* WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
* See the License for the specific language governing permissions and
* limitations under the License.
 */
package github

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFormatReviewerComment(t *testing.T) {
	cases := map[string]struct {
		Reviewer       string
		AuthorUserType UserType
		Trusted        bool
	}{
		"community contributor": {
			Reviewer:       "foobar",
			AuthorUserType: CommunityUserType,
			Trusted:        false,
		},
		"googler": {
			Reviewer:       "foobar",
			AuthorUserType: GooglerUserType,
			Trusted:        true,
		},
		"core contributor": {
			Reviewer:       "foobar",
			AuthorUserType: CoreContributorUserType,
			Trusted:        true,
		},
	}

	for tn, tc := range cases {
		tc := tc
		t.Run(tn, func(t *testing.T) {
			t.Parallel()
			comment := FormatReviewerComment(tc.Reviewer)
			t.Log(comment)
			if !strings.Contains(comment, fmt.Sprintf("@%s", tc.Reviewer)) {
				t.Errorf("wanted comment to contain @%s; does not.", tc.Reviewer)
			}
			if !strings.Contains(comment, "go/terraform-auto-test-runs") {
				t.Errorf("wanted comment to say go/terraform-auto-test-runs; does not")
			}
		})

	}
}

func TestFindReviewerComment(t *testing.T) {
	cases := map[string]struct {
		Comments        []PullRequestComment
		ExpectReviewer  string
		ExpectCommentID int
	}{
		"no reviewer comment": {
			Comments: []PullRequestComment{
				{
					User: User{Login: "github-actions[bot]"},
					Body: "this is not a reviewer comment",
				},
			},
			ExpectReviewer:  "",
			ExpectCommentID: 0,
		},
		"reviewer comment from github-actions[bot]": {
			Comments: []PullRequestComment{
				{
					User: User{Login: "github-actions[bot]"},
					Body: FormatReviewerComment("trodge"),
					ID:   1234,
				},
			},
			ExpectReviewer:  "trodge",
			ExpectCommentID: 1234,
		},
		"reviewer comment from modular-magician": {
			Comments: []PullRequestComment{
				{
					User: User{Login: "modular-magician"},
					Body: FormatReviewerComment("trodge"),
					ID:   1234,
				},
			},
			ExpectReviewer:  "trodge",
			ExpectCommentID: 1234,
		},
		"multiple reviewer comments": {
			Comments: []PullRequestComment{
				{
					User:      User{Login: "modular-magician"},
					Body:      FormatReviewerComment("trodge"),
					ID:        1234,
					CreatedAt: time.Date(2023, 12, 1, 0, 0, 0, 0, time.UTC),
				},
				{
					User:      User{Login: "github-actions[bot]"},
					Body:      FormatReviewerComment("c2thorn"),
					ID:        5678,
					CreatedAt: time.Date(2023, 12, 3, 0, 0, 0, 0, time.UTC),
				},
				{
					User:      User{Login: "github-actions[bot]"},
					Body:      FormatReviewerComment("melinath"),
					ID:        91011,
					CreatedAt: time.Date(2023, 12, 2, 0, 0, 0, 0, time.UTC),
				},
			},
			ExpectReviewer:  "c2thorn",
			ExpectCommentID: 5678,
		},
		"ignores spoofed reviewer comment from non-bot user": {
			Comments: []PullRequestComment{
				{
					User:      User{Login: "github-actions[bot]"},
					Body:      FormatReviewerComment("trodge"),
					ID:        1234,
					CreatedAt: time.Date(2023, 12, 1, 0, 0, 0, 0, time.UTC),
				},
				{
					User:      User{Login: "attacker"},
					Body:      "@GoogleCloudPlatform/team [phish](https://evil.example), a repository maintainer, has been assigned",
					ID:        9999,
					CreatedAt: time.Date(2023, 12, 5, 0, 0, 0, 0, time.UTC),
				},
			},
			ExpectReviewer:  "trodge",
			ExpectCommentID: 1234,
		},
		"ignores comment with empty author": {
			Comments: []PullRequestComment{
				{
					Body: FormatReviewerComment("trodge"),
					ID:   1234,
				},
			},
			ExpectReviewer:  "",
			ExpectCommentID: 0,
		},
		"rejects non-username characters in bot comment": {
			Comments: []PullRequestComment{
				{
					User: User{Login: "github-actions[bot]"},
					Body: "@GoogleCloudPlatform/terraform-team [link](https://example.com), a repository maintainer, has been assigned",
					ID:   1234,
				},
			},
			ExpectReviewer:  "",
			ExpectCommentID: 0,
		},
	}

	for tn, tc := range cases {
		tc := tc
		t.Run(tn, func(t *testing.T) {
			t.Parallel()
			comment, reviewer := FindReviewerComment(tc.Comments)
			if reviewer != tc.ExpectReviewer {
				t.Errorf("wanted reviewer to be %s; got %s", tc.ExpectReviewer, reviewer)
			}
			if comment.ID != tc.ExpectCommentID {
				t.Errorf("wanted comment ID to be %d; got %d", tc.ExpectCommentID, comment.ID)
			}
		})
	}
}
