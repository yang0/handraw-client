package viral

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CloudAccountInput carries account identity discovered via Handraw Cloud Relay (#540).
type CloudAccountInput struct {
	Platform   string            `json:"platform"` // wechat_article | wechat_channels
	Name       string            `json:"name"`
	Account    string            `json:"account"`    // WeChat alias / account id
	WxID       string            `json:"wxId"`       // WeChat origin id (gh_...)
	BizInfo    string            `json:"bizInfo"`    // WeChat biz / Channels finderId
	AvatarURL  string            `json:"avatarUrl"`
	Bio        string            `json:"bio"`
	Followers  int64             `json:"followers"`
	Group      string            `json:"group"`
	ProfileURL string            `json:"profileUrl"`
	Extra      map[string]string `json:"extra"`
}

// AddCloudAccount registers or updates a cloud-monitored account (WeChat Official Account or Channels).
// Cloud accounts are strictly manual/on-demand and are never auto-polled in the background.
func (s *RadarService) AddCloudAccount(in CloudAccountInput) (*RadarAccount, bool, error) {
	plat := NormalizePlatform(in.Platform)
	if plat != PlatformWechatArticle && plat != PlatformWechatChannels {
		return nil, false, fmt.Errorf("云端对标追踪目前仅支持公众号与视频号")
	}
	name := strings.TrimSpace(in.Name)
	account := strings.TrimSpace(in.Account)
	wxID := strings.TrimSpace(in.WxID)
	bizInfo := strings.TrimSpace(in.BizInfo)
	if name == "" {
		name = firstNonEmptyStr(account, wxID, bizInfo)
	}
	if name == "" {
		return nil, false, fmt.Errorf("缺少账号名称或标识")
	}

	userKey := firstNonEmptyStr(bizInfo, wxID, account, "name:"+name)
	params := map[string]string{}
	if account != "" {
		params["account"] = account
	}
	if wxID != "" {
		params["wxId"] = wxID
	}
	if bizInfo != "" {
		params["bizInfo"] = bizInfo
	}
	if name != "" {
		params["name"] = name
	}
	for k, v := range in.Extra {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			params[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}

	profileURL := strings.TrimSpace(in.ProfileURL)
	if profileURL == "" {
		if plat == PlatformWechatArticle {
			profileURL = "https://mp.weixin.qq.com/#handraw_cloud=" + userKey
		} else {
			profileURL = "https://channels.weixin.qq.com/#handraw_cloud=" + userKey
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)

	// Deduplicate against existing accounts of the same platform.
	for _, existing := range s.ListAccounts() {
		if existing.Platform != plat {
			continue
		}
		sameID := strings.EqualFold(existing.PlatformUserID, userKey)
		sameName := existing.Engine == RadarEngineCloud && strings.EqualFold(strings.TrimSpace(existing.Name), name)
		if sameID || sameName {
			existing.Engine = RadarEngineCloud
			existing.Name = name
			if account != "" {
				existing.Handle = account
			}
			if strings.TrimSpace(in.AvatarURL) != "" {
				existing.AvatarURL = normalizeHTTPURL(in.AvatarURL)
			}
			if strings.TrimSpace(in.Bio) != "" {
				existing.Bio = trimRuneLen(strings.TrimSpace(in.Bio), 180)
			}
			if in.Followers > existing.Followers {
				existing.Followers = in.Followers
			}
			if strings.TrimSpace(in.Group) != "" {
				existing.Group = strings.TrimSpace(in.Group)
			}
			existing.CloudParams = params
			existing.UpdatedAt = nowStr
			if err := s.saveAccount(&existing); err != nil {
				return nil, false, err
			}
			s.emit("viral_radar", map[string]any{"action": "account_added", "accountId": existing.ID})
			return &existing, false, nil
		}
	}

	acc := &RadarAccount{
		ID:             "ra_" + strings.ReplaceAll(uuid.New().String(), "-", "")[:12],
		Platform:       plat,
		Engine:         RadarEngineCloud,
		ProfileURL:     profileURL,
		PlatformUserID: userKey,
		CloudParams:    params,
		Name:           name,
		Handle:         account,
		AvatarURL:      normalizeHTTPURL(in.AvatarURL),
		Bio:            trimRuneLen(strings.TrimSpace(in.Bio), 180),
		Followers:      in.Followers,
		Group:          strings.TrimSpace(in.Group),
		Enabled:        true,
		Status:         RadarStatusIdle,
		CreatedAt:      nowStr,
		UpdatedAt:      nowStr,
	}
	if err := s.saveAccount(acc); err != nil {
		return nil, false, err
	}
	s.emit("viral_radar", map[string]any{"action": "account_added", "accountId": acc.ID})
	return acc, true, nil
}

// CloudQueryParamsForAccount builds the canonical action & params for querying a cloud account's works.
func CloudQueryParamsForAccount(acc RadarAccount) (action string, params map[string]any, ok bool) {
	switch acc.Platform {
	case PlatformWechatArticle:
		p := map[string]any{"page": 1}
		if acc.CloudParams != nil {
			if v := strings.TrimSpace(acc.CloudParams["account"]); v != "" {
				p["account"] = v
			}
			if v := strings.TrimSpace(acc.CloudParams["wxId"]); v != "" {
				p["wxId"] = v
			}
			if v := strings.TrimSpace(acc.CloudParams["bizInfo"]); v != "" {
				p["bizInfo"] = v
			}
		}
		if len(p) == 1 {
			// Fallback to handle or platformUserId
			if h := strings.TrimSpace(acc.Handle); h != "" {
				p["account"] = h
			} else if uid := strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"); uid != "" {
				p["account"] = uid
			} else {
				return "", nil, false
			}
		}
		return "wechat.user_works", p, true
	case PlatformWechatChannels:
		nick := strings.TrimSpace(acc.Name)
		if nick == "" && acc.CloudParams != nil {
			nick = firstNonEmptyStr(acc.CloudParams["name"], acc.CloudParams["account"])
		}
		if nick == "" {
			nick = firstNonEmptyStr(acc.Handle, strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"))
		}
		if nick == "" {
			return "", nil, false
		}
		return "channels.user_works", map[string]any{
			"nickname": nick,
			"page":     1,
		}, true
	default:
		return "", nil, false
	}
}

// CloudDetailQueryForPost returns the RedFoxHub detail action & params for a WeChat article or Channels post.
func CloudDetailQueryForPost(post *RadarPost) (action string, params map[string]any, ok bool) {
	if post == nil {
		return "", nil, false
	}
	// Extract the raw upstream item ID from canonicalKey (format "<prefix>:<id>") or post.ID.
	rawID := ""
	if idx := strings.LastIndex(post.CanonicalKey, ":"); idx >= 0 && idx+1 < len(post.CanonicalKey) {
		rawID = strings.TrimSpace(post.CanonicalKey[idx+1:])
	}
	if rawID == "" {
		rawID = strings.TrimSpace(post.ID)
	}
	if rawID == "" || strings.HasPrefix(rawID, "http") {
		return "", nil, false
	}
	switch post.Platform {
	case PlatformWechatArticle:
		return "wechat.work_detail", map[string]any{"workUuid": rawID}, true
	case PlatformWechatChannels:
		return "channels.work_detail", map[string]any{"videoId": rawID}, true
	default:
		return "", nil, false
	}
}

// ApplyCloudPostDetail persists fetched cloud detail fields onto an existing RadarPost.
func (s *RadarService) ApplyCloudPostDetail(postID, title, summary, fullText, videoURL, coverURL string, m Metrics) (*RadarPost, error) {
	post, err := s.GetPost(postID)
	if err != nil {
		return nil, err
	}
	if t := strings.TrimSpace(title); t != "" && post.Title == "" {
		post.Title = t
	}
	if sm := strings.TrimSpace(summary); sm != "" {
		post.Summary = trimRuneLen(sm, 500)
	}
	if ft := strings.TrimSpace(fullText); ft != "" {
		post.FullText = trimRuneLen(ft, 16000)
	}
	if vu := normalizeHTTPURL(videoURL); vu != "" {
		post.VideoURL = vu
	}
	if cu := normalizeHTTPURL(coverURL); cu != "" && post.CoverURL == "" {
		post.CoverURL = cu
	}
	if m.Views > post.Metrics.Views {
		post.Metrics.Views = m.Views
	}
	if m.Likes > post.Metrics.Likes {
		post.Metrics.Likes = m.Likes
	}
	if m.Collects > post.Metrics.Collects {
		post.Metrics.Collects = m.Collects
	}
	if m.Comments > post.Metrics.Comments {
		post.Metrics.Comments = m.Comments
	}
	if m.Shares > post.Metrics.Shares {
		post.Metrics.Shares = m.Shares
	}
	post.FullFetchedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.savePost(post); err != nil {
		return nil, err
	}
	s.emit("viral_radar", map[string]any{"action": "post_updated", "postId": post.ID})
	return post, nil
}
