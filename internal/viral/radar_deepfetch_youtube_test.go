package viral

import (
	"testing"
)

func TestParseYouTubeCommentsFromNextJSON(t *testing.T) {
	modern := `{
		"frameworkUpdates": {
			"entityBatchUpdate": {
				"mutations": [
					{
						"payload": {
							"commentEntityPayload": {
								"properties": {
									"content": {"content": "This tutorial is super clear!"},
									"publishedTime": "2 days ago"
								},
								"author": {"displayName": "@alice"},
								"toolbar": {"likeCountNotliked": "1.2K"}
							}
						}
					}
				]
			}
		}
	}`
	got := parseYouTubeCommentsFromNextJSON([]byte(modern), 10)
	if len(got) != 1 {
		t.Fatalf("expected 1 modern comment, got %d", len(got))
	}
	if got[0].Author != "@alice" || got[0].Content != "This tutorial is super clear!" || got[0].Likes != 1200 || got[0].Time != "2 days ago" {
		t.Fatalf("unexpected modern comment: %+v", got[0])
	}

	legacy := `{
		"onResponseReceivedEndpoints": [{
			"reloadContinuationItemsCommand": {
				"continuationItems": [{
					"commentThreadRenderer": {
						"comment": {
							"commentRenderer": {
								"authorText": {"simpleText": "Bob"},
								"contentText": {"runs": [{"text": "Great "}, {"text": "video!"}]},
								"publishedTimeText": {"runs": [{"text": "1 week ago"}]},
								"voteCount": {"simpleText": "345"}
							}
						}
					}
				}]
			}
		}]
	}`
	got2 := parseYouTubeCommentsFromNextJSON([]byte(legacy), 10)
	if len(got2) != 1 || got2[0].Author != "Bob" || got2[0].Content != "Great video!" || got2[0].Likes != 345 {
		t.Fatalf("unexpected legacy comment: %+v", got2)
	}
}

func TestExtractYouTubeContinuationAndLikes(t *testing.T) {
	initialData := `{
		"contents": {
			"twoColumnWatchNextResults": {
				"results": {
					"results": {
						"contents": [
							{"videoPrimaryInfoRenderer": {"likeCount": 48210}},
							{"itemSectionRenderer": {"sectionIdentifier": "comments-section", "contents": [{"continuationItemRenderer": {"continuationEndpoint": {"continuationCommand": {"token": "Eg0SC2RRdzR3OVdnWGNRGAYyJSIRIgtEUnc0dzlXZ1hjUTAAGAE"}}}}]}}
						]
					}
				}
			}
		}
	}`
	if likes := extractYouTubeLikeCountFromInitialData(initialData); likes != 48210 {
		t.Fatalf("likes = %d, want 48210", likes)
	}
	if tok := extractYouTubeCommentsContinuation(initialData); tok != "Eg0SC2RRdzR3OVdnWGNRGAYyJSIRIgtEUnc0dzlXZ1hjUTAAGAE" {
		t.Fatalf("continuation token = %q", tok)
	}
}
