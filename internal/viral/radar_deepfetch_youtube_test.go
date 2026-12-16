package viral

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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
								"toolbar": {"likeCountLiked": "124", "likeCountNotliked": "123"}
							}
						}
					}
				]
			}
		}
	}`
	got := parseYouTubeCommentsFromNextJSON([]byte(modern), 10)
	if len(got) != 1 || got[0].Author != "@alice" || got[0].Likes != 124 || got[0].Time != "2 days ago" {
		t.Fatalf("unexpected modern comment parse: %+v", got)
	}

	legacy := `{
		"onResponseReceivedEndpoints": [
			{"appendContinuationItemsAction": {"continuationItems": [
				{"commentThreadRenderer": {"comment": {"commentRenderer": {
					"authorText": {"simpleText": "Bob"},
					"contentText": {"runs": [{"text": "Great"}, {"text": " insights"}]},
					"voteCount": {"simpleText": "1.2K"},
					"publishedTimeText": {"runs": [{"text": "5 days ago"}]}
				}}}}
			]}}
		]
	}`
	got2 := parseYouTubeCommentsFromNextJSON([]byte(legacy), 10)
	if len(got2) != 1 || got2[0].Author != "Bob" || got2[0].Content != "Great insights" || got2[0].Likes != 1200 {
		t.Fatalf("unexpected legacy comment parse: %+v", got2)
	}
}

func TestExtractYouTubeContinuationAndLikes(t *testing.T) {
	initialData := `{
		"contents": {
			"twoColumnWatchNextResults": {
				"results": {
					"results": {
						"contents": [
							{"videoPrimaryInfoRenderer": {"videoActions": {"menuRenderer": {"topLevelButtons": [
								{"segmentedLikeDislikeButtonViewModel": {"likeButtonViewModel": {"likeButtonViewModel": {"toggleButtonViewModel": {"toggleButtonViewModel": {"defaultButtonViewModel": {"buttonViewModel": {"accessibilityText": "like this video along with 48,210 other people"}}}}}}}}}
							]}}}},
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

func TestDeepFetchEngineForPlatformYouTubeUsesExtension(t *testing.T) {
	if got := DeepFetchEngineForPlatform(PlatformYouTube); got != RadarEngineExtension {
		t.Fatalf("DeepFetchEngineForPlatform(youtube) = %q, want %q", got, RadarEngineExtension)
	}
	if !isWorkerVersionOlder("1.3.12", "1.3.13") || !isWorkerVersionOlder("1.3.9", "1.3.13") || isWorkerVersionOlder("1.3.13", "1.3.13") || isWorkerVersionOlder("1.4.0", "1.3.13") {
		t.Fatalf("unexpected isWorkerVersionOlder results")
	}
}

func TestFetchYouTubePostDeepDirect429SuggestsExtension(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	post := &RadarPost{Platform: PlatformYouTube, SourceURL: srv.URL}
	out := &DeepFetchWorkerReport{}
	err := fetchYouTubePostDeepDirect(context.Background(), srv.Client(), post, out, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") || !strings.Contains(err.Error(), "灵感捕手") {
		t.Fatalf("expected 429 clipper hint error, got %v", err)
	}
}
