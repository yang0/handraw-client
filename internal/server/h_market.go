package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/plugins"
	"github.com/yang0/handraw-client/internal/settings"
)

type pluginInstallTask struct {
	Name            string             `json:"name"`
	Title           string             `json:"title,omitempty"`
	Version         string             `json:"version,omitempty"`
	Status          string             `json:"status"` // running | done | error | canceled
	Stage           string             `json:"stage"`  // connecting | downloading | extracting | enabling
	Message         string             `json:"message"`
	Percent         int                `json:"percent,omitempty"`
	DownloadedBytes int64              `json:"downloadedBytes,omitempty"`
	TotalBytes      int64              `json:"totalBytes,omitempty"`
	Mirror          string             `json:"mirror,omitempty"`
	StartedAt       int64              `json:"startedAt"`
	Error           string             `json:"error,omitempty"`
	cancel          context.CancelFunc `json:"-"`
}

func (s *Server) snapshotPluginInstalls() []pluginInstallTask {
	s.pluginInstallMu.Lock()
	defer s.pluginInstallMu.Unlock()
	out := make([]pluginInstallTask, 0, len(s.pluginInstalls))
	for _, t := range s.pluginInstalls {
		if t != nil {
			out = append(out, *t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt < out[j].StartedAt })
	return out
}

func (s *Server) pluginMarketInstalls(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{"installs": s.snapshotPluginInstalls()}, nil
}

func (s *Server) pluginMarketInstallCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		return nil, bad("缺少插件名称")
	}
	s.pluginInstallMu.Lock()
	task := s.pluginInstalls[name]
	var cancel context.CancelFunc
	var snap pluginInstallTask
	if task != nil {
		cancel = task.cancel
		task.Status = "canceled"
		task.Message = "正在取消安装…"
		snap = *task
	}
	s.pluginInstallMu.Unlock()
	if cancel == nil {
		return map[string]any{"ok": true, "canceled": false}, nil
	}
	s.Emit("plugin_install", snap)
	cancel()
	return map[string]any{"ok": true, "canceled": true}, nil
}

type marketViewPlugin struct {
	SourceID         string                 `json:"sourceId"`
	SourceName       string                 `json:"sourceName"`
	OfficialSource   bool                   `json:"officialSource"`
	Name             string                 `json:"name"`
	Title            string                 `json:"title"`
	Description      string                 `json:"description"`
	Icon             string                 `json:"icon,omitempty"`
	Author           string                 `json:"author,omitempty"`
	Homepage         string                 `json:"homepage,omitempty"`
	RepositoryURL    string                 `json:"repositoryUrl,omitempty"`
	Categories       []string               `json:"categories"`
	Labels           []string               `json:"labels"`
	Featured         float64                `json:"featured"`
	LatestVersion    string                 `json:"latestVersion"`
	LatestCommit     string                 `json:"latestCommit,omitempty"`
	InstallType      string                 `json:"installType"` // git | npm
	SizeBytes        int64                  `json:"sizeBytes,omitempty"`
	SizeSource       string                 `json:"sizeSource,omitempty"`
	HasSubdir        bool                   `json:"hasSubdir,omitempty"`
	PublishTimestamp int64                  `json:"publishTimestamp"`
	Installed        bool                   `json:"installed"`
	InstalledID      string                 `json:"installedId,omitempty"`
	InstalledVersion string                 `json:"installedVersion,omitempty"`
	InstalledCommit  string                 `json:"installedCommit,omitempty"`
	Enabled          bool                   `json:"enabled"`
	UpdateAvailable  bool                   `json:"updateAvailable"`
	UpdateReason     string                 `json:"updateReason,omitempty"`
	Pricing          *plugins.MarketPricing  `json:"pricing,omitempty"`
	Delivery         *plugins.MarketDelivery `json:"delivery,omitempty"`
	Versions         []plugins.MarketVersion `json:"versions"`
}

type pluginMarketSourceStatus struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	ActiveMirror string `json:"activeMirror,omitempty"`
	ActiveURL    string `json:"activeUrl,omitempty"`
	Official     bool   `json:"official,omitempty"`
	Enabled      bool   `json:"enabled"`
	Count        int    `json:"count"`
	Error        string `json:"error,omitempty"`
}

func pluginMarketCandidateURLs(src settings.PluginMarketSource, preferredMirror string) []struct {
	mirror string
	url    string
} {
	var out []struct {
		mirror string
		url    string
	}
	seen := map[string]bool{}
	add := func(m, u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
			seen[u] = true
			out = append(out, struct {
				mirror string
				url    string
			}{mirror: m, url: u})
		}
	}
	order := []string{"atomgit", "github", "gitee"}
	if settings.NormalizeMarketMirror(preferredMirror) == "github" {
		order = []string{"github", "atomgit", "gitee"}
	}
	for _, m := range order {
		if src.Mirrors != nil {
			add(m, src.Mirrors[m])
		}
	}
	for m, u := range src.Mirrors {
		add(m, u)
	}
	add("", src.URL)
	return out
}

func (s *Server) getMarketCache(key string, ttl time.Duration) (json.RawMessage, bool) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if c, ok := s.cache[key]; ok && time.Since(c.at) < ttl {
		return c.data, true
	}
	return nil, false
}

func (s *Server) setMarketCache(key string, data json.RawMessage) {
	s.cacheMu.Lock()
	s.cache[key] = cached{at: time.Now(), data: data}
	s.cacheMu.Unlock()
}

type cachedPluginSize struct {
	Bytes  int64  `json:"bytes"`
	Source string `json:"source,omitempty"`
	Found  bool   `json:"found"`
}

type sizeProbeTarget struct {
	name    string
	cacheKey string
	version plugins.MarketVersion
}

func pluginSizeCacheKey(name string, v plugins.MarketVersion) string {
	return fmt.Sprintf("plugin_size:%s|%s|%s|%s",
		strings.ToLower(strings.TrimSpace(name)),
		strings.TrimSpace(v.Version),
		strings.ToLower(strings.TrimSpace(v.Source.Type)),
		strings.TrimSpace(v.Source.URL),
	)
}

func (s *Server) lookupCachedPluginSize(key string) (cachedPluginSize, bool) {
	s.cacheMu.Lock()
	c, ok := s.cache[key]
	s.cacheMu.Unlock()
	if !ok {
		return cachedPluginSize{}, false
	}
	var cs cachedPluginSize
	if err := json.Unmarshal(c.data, &cs); err != nil {
		return cachedPluginSize{}, false
	}
	ttl := 6 * time.Hour
	if !cs.Found {
		ttl = 15 * time.Minute
	}
	if time.Since(c.at) >= ttl {
		return cachedPluginSize{}, false
	}
	return cs, true
}

func (s *Server) storeCachedPluginSize(key string, cs cachedPluginSize) {
	if b, err := json.Marshal(cs); err == nil {
		s.setMarketCache(key, b)
	}
}

func (s *Server) queuePluginSizeProbes(targets []sizeProbeTarget) {
	if len(targets) == 0 {
		return
	}
	var queued []sizeProbeTarget
	s.sizeProbeMu.Lock()
	if s.sizeProbing == nil {
		s.sizeProbing = map[string]bool{}
	}
	for _, t := range targets {
		if s.sizeProbing[t.cacheKey] {
			continue
		}
		s.sizeProbing[t.cacheKey] = true
		queued = append(queued, t)
	}
	s.sizeProbeMu.Unlock()
	if len(queued) == 0 {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			sem     = make(chan struct{}, 4)
			updates = map[string]map[string]any{}
		)
		for _, item := range queued {
			wg.Add(1)
			go func(t sizeProbeTarget) {
				defer wg.Done()
				defer func() {
					s.sizeProbeMu.Lock()
					delete(s.sizeProbing, t.cacheKey)
					s.sizeProbeMu.Unlock()
				}()
				sem <- struct{}{}
				defer func() { <-sem }()

				sz, src, ok := plugins.ProbeMarketPluginSize(ctx, t.name, t.version)
				s.storeCachedPluginSize(t.cacheKey, cachedPluginSize{Bytes: sz, Source: src, Found: ok})
				if ok && sz > 0 {
					mu.Lock()
					updates[t.name] = map[string]any{
						"sizeBytes":  sz,
						"sizeSource": src,
					}
					mu.Unlock()
				}
			}(item)
		}
		wg.Wait()
		if len(updates) > 0 {
			s.Emit("plugin_market_sizes", map[string]any{"sizes": updates})
		}
	}()
}

const pluginMarketIndexFreshTTL = 10 * time.Minute

func (s *Server) fetchMarketCachedMirror(ctx context.Context, src settings.PluginMarketSource, preferredMirror string, force bool) (plugins.MarketIndex, string, string, error) {
	cands := pluginMarketCandidateURLs(src, preferredMirror)
	if len(cands) == 0 {
		return plugins.MarketIndex{}, "", "", fmt.Errorf("未配置有效的市场地址")
	}
	// First check if any candidate already has a SQLite/L1 SWR cache entry so
	// switching to the Plugin Market renders instantaneously and refreshes in background (#469).
	if !force {
		for _, c := range cands {
			swrKey := "swr_plugin_market_idx_v1:" + swrShortHash(c.url)
			if _, has := s.getSWRCacheEntry(swrKey, "", ""); has {
				candURL := c.url
				res, err := s.serveSQLiteSWR(ctx, swrOptions{
					Key:            swrKey,
					FreshTTL:       pluginMarketIndexFreshTTL,
					ForceRefresh:   false,
					AllowSWR:       true,
					EventName:      "plugin_market_updated",
					EventPayload:   map[string]any{"sourceId": src.ID},
					RefreshTimeout: 15 * time.Second,
					Fetch: func(fctx context.Context) (json.RawMessage, error) {
						idx, ferr := plugins.FetchMarketIndex(fctx, candURL)
						if ferr != nil {
							return nil, ferr
						}
						return json.Marshal(idx)
					},
				})
				if err == nil && len(res.Payload) > 0 {
					var idx plugins.MarketIndex
					if json.Unmarshal(res.Payload, &idx) == nil && idx.Format == 1 {
						return idx, c.mirror, c.url, nil
					}
				}
			}
		}
	}
	var lastErr error
	for _, c := range cands {
		key := "market:" + c.url
		swrKey := "swr_plugin_market_idx_v1:" + swrShortHash(c.url)
		if !force {
			if b, ok := s.getMarketCache(key, pluginMarketIndexFreshTTL); ok {
				var idx plugins.MarketIndex
				if err := json.Unmarshal(b, &idx); err == nil && idx.Format == 1 {
					return idx, c.mirror, c.url, nil
				}
			}
		}
		idx, err := plugins.FetchMarketIndex(ctx, c.url)
		if err != nil {
			lastErr = err
			continue
		}
		if b, err := json.Marshal(idx); err == nil {
			s.setMarketCache(key, b)
			s.setSWRCacheEntry(swrKey, "", "", b)
		}
		return idx, c.mirror, c.url, nil
	}
	return plugins.MarketIndex{}, "", "", lastErr
}

func (s *Server) fetchMarketCached(ctx context.Context, src settings.PluginMarketSource, force bool) (plugins.MarketIndex, error) {
	st := settings.Get()
	idx, _, _, err := s.fetchMarketCachedMirror(ctx, src, st.PreferredMarketMirror, force)
	return idx, err
}

func (s *Server) pluginMarketList(w http.ResponseWriter, r *http.Request) (any, error) {
	force := r.URL.Query().Get("refresh") == "1"
	st := settings.Get()
	mirror := settings.NormalizeMarketMirror(firstStr(strings.TrimSpace(r.URL.Query().Get("mirror")), st.PreferredMarketMirror))
	sources := st.PluginMarkets
	if len(sources) == 0 {
		sources = settings.DefaultPluginMarkets()
	}

	installedByName := map[string]plugins.Community{}
	for _, c := range s.Plugins.ListCommunity(s.enabledPlugins()) {
		installedByName[c.ID] = c
		if c.DSH != nil && c.DSH.PackageName != "" {
			installedByName[c.DSH.PackageName] = c
		}
	}

	categories := map[string]string{}
	labels := map[string]string{}
	var items []marketViewPlugin
	var errs []map[string]string
	var sourceStatuses []pluginMarketSourceStatus
	var sizeProbes []sizeProbeTarget

	for _, src := range sources {
		sst := pluginMarketSourceStatus{
			ID:       src.ID,
			Name:     src.Name,
			URL:      src.URL,
			Official: src.Official,
			Enabled:  src.Enabled,
		}
		if !src.Enabled {
			sourceStatuses = append(sourceStatuses, sst)
			continue
		}
		idx, activeMirror, activeURL, err := s.fetchMarketCachedMirror(r.Context(), src, mirror, force)
		if err != nil {
			sst.Error = err.Error()
			sourceStatuses = append(sourceStatuses, sst)
			errs = append(errs, map[string]string{"sourceId": src.ID, "name": src.Name, "error": err.Error()})
			continue
		}
		sst.ActiveMirror = activeMirror
		sst.ActiveURL = activeURL
		sst.Count = len(idx.Plugins)
		sourceStatuses = append(sourceStatuses, sst)
		for k, v := range idx.Metadata.Categories {
			if _, ok := categories[k]; !ok {
				categories[k] = v.Title.Pick("zh", "zh-CN", "en")
			}
		}
		for k, v := range idx.Metadata.Labels {
			if _, ok := labels[k]; !ok {
				labels[k] = v.Title.Pick("zh", "zh-CN", "en")
			}
		}
		for _, p := range idx.Plugins {
			if len(p.Versions) == 0 {
				continue
			}
			latest := p.Versions[0]
			inst, hasInst := installedByName[p.Name]
			if !hasInst {
				if c, ok := installedByName[strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(p.Name, "@"), "/", "-"))]; ok {
					inst, hasInst = c, true
				}
			}
			title := p.Title.Pick("zh", "zh-CN", "en")
			if title == "" {
				title = p.Name
			}
			desc := p.Description.Pick("zh", "zh-CN", "en")
			cats := p.Metadata.Categories
			if cats == nil {
				cats = []string{}
			}
			lbls := p.Metadata.Labels
			if lbls == nil {
				lbls = []string{}
			}
			repoURL := ""
			if p.Repository != nil {
				repoURL = strings.TrimSpace(p.Repository.URL)
			}
			instCommit := ""
			if hasInst && inst.Install != nil {
				instCommit = inst.Install.Commit
			}
			updateAvail, updateReason := marketPluginHasUpdate(hasInst, inst, latest)
			sizeBytes := latest.SizeBytes
			sizeSource := ""
			if sizeBytes <= 0 && p.SizeBytes > 0 {
				sizeBytes = p.SizeBytes
			}
			if sizeBytes > 0 {
				sizeSource = "index"
			} else {
				ck := pluginSizeCacheKey(p.Name, latest)
				if cs, hit := s.lookupCachedPluginSize(ck); hit {
					if cs.Found && cs.Bytes > 0 {
						sizeBytes = cs.Bytes
						sizeSource = cs.Source
					}
				} else {
					sizeProbes = append(sizeProbes, sizeProbeTarget{
						name:     p.Name,
						cacheKey: ck,
						version:  latest,
					})
				}
			}
			hasSubdir := strings.TrimSpace(latest.Source.Directory) != "" || (p.Repository != nil && strings.TrimSpace(p.Repository.Directory) != "")
			items = append(items, marketViewPlugin{
				SourceID:         src.ID,
				SourceName:       src.Name,
				OfficialSource:   src.Official,
				Name:             p.Name,
				Title:            title,
				Description:      desc,
				Icon:             p.Icon,
				Author:           p.Author,
				Homepage:         p.Homepage,
				RepositoryURL:    repoURL,
				Categories:       cats,
				Labels:           lbls,
				Featured:         p.Metadata.SortKeys["featured"],
				LatestVersion:    latest.Version,
				LatestCommit:     plugins.ShortCommit(latest.Source.Commit),
				InstallType:      latest.Source.Type,
				SizeBytes:        sizeBytes,
				SizeSource:       sizeSource,
				HasSubdir:        hasSubdir,
				PublishTimestamp: latest.PublishTimestamp,
				Installed:        hasInst,
				InstalledID:      inst.ID,
				InstalledVersion: inst.Version,
				InstalledCommit:  plugins.ShortCommit(instCommit),
				Enabled:          hasInst && inst.Enabled,
				UpdateAvailable:  updateAvail,
				UpdateReason:     updateReason,
				Pricing:          p.Pricing,
				Delivery:         p.Delivery,
				Versions:         p.Versions,
			})
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].OfficialSource != items[j].OfficialSource {
			return items[i].OfficialSource
		}
		if items[i].Featured != items[j].Featured {
			return items[i].Featured > items[j].Featured
		}
		return items[i].Name < items[j].Name
	})

	if items == nil {
		items = []marketViewPlugin{}
	}
	if errs == nil {
		errs = []map[string]string{}
	}
	s.queuePluginSizeProbes(sizeProbes)
	return map[string]any{
		"defaultMirror": mirror,
		"sources":       sourceStatuses,
		"categories":    categories,
		"labels":        labels,
		"plugins":       items,
		"errors":        errs,
	}, nil
}

func (s *Server) pluginMarketAddSource(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		URL  string `json:"url"`
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	u := strings.TrimSpace(body.URL)
	if u == "" {
		return nil, bad("请填写插件市场 index.json 地址")
	}
	idx, err := plugins.FetchMarketIndex(r.Context(), u)
	if err != nil {
		return nil, bad(err.Error())
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = idx.Title.Pick("zh", "zh-CN", "en")
	}
	if name == "" {
		name = "自定义插件市场"
	}
	id := fmt.Sprintf("custom-%d", time.Now().UnixMilli())
	st, err := settings.Update(func(st *settings.Settings) error {
		for _, cur := range st.PluginMarkets {
			if strings.EqualFold(strings.TrimSpace(cur.URL), u) {
				return fmt.Errorf("该市场源已存在")
			}
		}
		st.PluginMarkets = append(st.PluginMarkets, settings.PluginMarketSource{
			ID:      id,
			Name:    name,
			URL:     u,
			Enabled: true,
		})
		return nil
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	if b, err := json.Marshal(idx); err == nil {
		s.setMarketCache("market:"+u, b)
	}
	return map[string]any{"sources": st.PluginMarkets}, nil
}

func (s *Server) pluginMarketRemoveSource(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少市场源 ID")
	}
	st, err := settings.Update(func(st *settings.Settings) error {
		var next []settings.PluginMarketSource
		found := false
		for _, cur := range st.PluginMarkets {
			if cur.ID == id {
				if cur.Official {
					return fmt.Errorf("官方默认插件市场源不能删除")
				}
				found = true
				continue
			}
			next = append(next, cur)
		}
		if !found {
			return fmt.Errorf("未找到市场源 %s", id)
		}
		st.PluginMarkets = next
		return nil
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	return map[string]any{"sources": st.PluginMarkets}, nil
}

func (s *Server) pluginMarketInstall(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		SourceID string `json:"sourceId"`
		Name     string `json:"name"`
		Version  string `json:"version"`
		Enable   bool   `json:"enable"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		return nil, bad("缺少插件名称")
	}
	st := settings.Get()
	var targetSrc *settings.PluginMarketSource
	for i := range st.PluginMarkets {
		if body.SourceID == "" || st.PluginMarkets[i].ID == body.SourceID {
			targetSrc = &st.PluginMarkets[i]
			break
		}
	}
	if targetSrc == nil {
		return nil, notFound("找不到指定的插件市场源")
	}
	idx, err := s.fetchMarketCached(r.Context(), *targetSrc, false)
	if err != nil {
		return nil, bad(err.Error())
	}
	var targetPlugin *plugins.MarketPlugin
	for i := range idx.Plugins {
		if idx.Plugins[i].Name == name {
			targetPlugin = &idx.Plugins[i]
			break
		}
	}
	if targetPlugin == nil || len(targetPlugin.Versions) == 0 {
		return nil, notFound("市场中未找到插件 " + name)
	}
	chosen := targetPlugin.Versions[0]
	if strings.TrimSpace(body.Version) != "" {
		found := false
		for _, v := range targetPlugin.Versions {
			if v.Version == strings.TrimSpace(body.Version) {
				chosen = v
				found = true
				break
			}
		}
		if !found {
			return nil, notFound("未找到版本 " + body.Version)
		}
	}
	// Check if upgrading an existing plugin so we safely stop DSH sidecar on Windows
	// and preserve enabled state & upgrade audit metadata.
	var prevInst *plugins.Community
	for _, existing := range s.Plugins.ListCommunity(s.enabledPlugins()) {
		if matchMarketName(existing, targetPlugin.Name) {
			cp := existing
			prevInst = &cp
			break
		}
	}
	wasEnabled := prevInst != nil && prevInst.Enabled
	if prevInst != nil {
		if prevInst.Kind == "dsh" && prevInst.Enabled && s.DSH != nil {
			s.DSH.Stop()
		}
		if s.Galleries != nil {
			s.Galleries.UnregisterByOwner(prevInst.ID)
		}
	}

	installCtx, installCancel := context.WithCancel(r.Context())
	defer installCancel()

	task := &pluginInstallTask{
		Name:      targetPlugin.Name,
		Title:     firstStr(targetPlugin.Title.Pick("zh", "en"), targetPlugin.Name),
		Version:   chosen.Version,
		Status:    "running",
		Stage:     "connecting",
		Message:   "正在准备下载插件…",
		StartedAt: time.Now().UnixMilli(),
		cancel:    installCancel,
	}
	s.pluginInstallMu.Lock()
	if s.pluginInstalls == nil {
		s.pluginInstalls = map[string]*pluginInstallTask{}
	}
	if existing := s.pluginInstalls[targetPlugin.Name]; existing != nil && existing.Status == "running" {
		s.pluginInstallMu.Unlock()
		return nil, bad("该插件已在安装中，请等待完成或先取消")
	}
	s.pluginInstalls[targetPlugin.Name] = task
	initSnap := *task
	s.pluginInstallMu.Unlock()
	s.Emit("plugin_install", initSnap)

	finishTask := func(status, msg, errMsg string) {
		s.pluginInstallMu.Lock()
		if cur := s.pluginInstalls[targetPlugin.Name]; cur == task {
			delete(s.pluginInstalls, targetPlugin.Name)
		}
		task.Status = status
		if msg != "" {
			task.Message = msg
		}
		task.Error = errMsg
		if status == "done" {
			task.Percent = 100
		}
		snap := *task
		s.pluginInstallMu.Unlock()
		s.Emit("plugin_install", snap)
	}

	updateProgress := func(p plugins.InstallProgress) {
		s.pluginInstallMu.Lock()
		if task.Status == "canceled" {
			s.pluginInstallMu.Unlock()
			return
		}
		if p.Stage != "" {
			task.Stage = p.Stage
		}
		if p.Message != "" {
			task.Message = p.Message
		}
		if p.Percent > 0 {
			task.Percent = p.Percent
		}
		if p.DownloadedBytes > 0 {
			task.DownloadedBytes = p.DownloadedBytes
		}
		if p.TotalBytes > 0 {
			task.TotalBytes = p.TotalBytes
		}
		if p.Mirror != "" {
			task.Mirror = p.Mirror
		}
		snap := *task
		s.pluginInstallMu.Unlock()
		s.Emit("plugin_install", snap)
	}

	installCtx = plugins.WithPreferMirror(installCtx, settings.NormalizeMarketMirror(st.PreferredMarketMirror))
	installCtx = plugins.WithInstallProgress(installCtx, updateProgress)

	c, err := s.Plugins.InstallFromMarketVersion(installCtx, targetPlugin.Name, chosen, targetSrc.URL)
	if err != nil {
		if wasEnabled && s.DSH != nil {
			_ = s.SyncDSH(context.Background())
		}
		if errors.Is(err, context.Canceled) || installCtx.Err() != nil {
			finishTask("canceled", "已取消安装", "")
			return nil, bad("已取消安装")
		}
		finishTask("error", "安装失败", err.Error())
		return nil, bad(err.Error())
	}
	if c.Install != nil {
		meta := *c.Install
		meta.MarketSource = targetSrc.ID
		if prevInst != nil {
			meta.UpdatedAt = time.Now().UnixMilli()
			meta.UpdatedFrom = firstStr(prevInst.Version, plugins.ShortCommit(installCommitOf(*prevInst)))
			meta.UpdatedTo = firstStr(c.Version, chosen.Version, plugins.ShortCommit(meta.Commit))
		}
		_ = s.Plugins.SaveInstallMeta(c.ID, meta)
		c.Install = &meta
	}
	s.invalidatePluginUpdateCache()
	shouldEnable := body.Enable || wasEnabled
	if shouldEnable && !(c.Kind == "dsh" && c.DSH != nil && c.DSH.Compat == "unsupported") {
		updateProgress(plugins.InstallProgress{Stage: "enabling", Message: "正在启用并启动插件工作台…", Percent: 97})
		_, _ = settings.Update(func(st *settings.Settings) error {
			if st.Plugins == nil {
				st.Plugins = map[string]bool{}
			}
			st.Plugins["community:"+c.ID] = true
			return nil
		})
		c.Enabled = true
		if c.Kind == "dsh" && s.DSH != nil {
			if err := s.SyncDSH(installCtx); err != nil {
				_, _ = settings.Update(func(st *settings.Settings) error {
					st.Plugins["community:"+c.ID] = false
					return nil
				})
				c.Enabled = false
				finishTask("error", "插件已安装，但启用失败", err.Error())
				return nil, bad("插件已安装，但启用失败：" + err.Error())
			}
		}
	}
	finishTask("done", "安装完成", "")
	s.Emit("plugins", s.Plugins.States())
	return map[string]any{"plugin": c}, nil
}

// marketIcon serves remote plugin market icons (fixing GitHub Raw's text/plain
// Content-Type for .svg files so Chromium WebView renders them properly).
func (s *Server) marketIcon(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://127.0.0.1") && !strings.HasPrefix(rawURL, "http://localhost") {
		http.NotFound(w, r)
		return
	}
	cacheKey := "market-icon:" + rawURL
	var body []byte
	if b, ok := s.getMarketCache(cacheKey, 30*time.Minute); ok {
		body = b
	} else {
		client := &http.Client{Timeout: 10 * time.Second}
		if s.Site != nil && s.Site.MediaHTTP != nil {
			client = s.Site.MediaHTTP
		}
		var fetched []byte
		for attempt := 0; attempt < 2; attempt++ {
			if attempt > 0 {
				select {
				case <-r.Context().Done():
					http.NotFound(w, r)
					return
				case <-time.After(250 * time.Millisecond):
				}
			}
			reqCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			req, err := http.NewRequestWithContext(reqCtx, "GET", rawURL, nil)
			if err != nil {
				cancel()
				http.NotFound(w, r)
				return
			}
			req.Header.Set("User-Agent", "handraw-client")
			resp, err := client.Do(req)
			if err != nil {
				cancel()
				if r.Context().Err() != nil {
					http.NotFound(w, r)
					return
				}
				continue
			}
			status := resp.StatusCode
			if status == http.StatusOK {
				b, rerr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
				resp.Body.Close()
				cancel()
				if rerr == nil && len(b) > 0 {
					fetched = b
					break
				}
				continue
			}
			resp.Body.Close()
			cancel()
			if status < 500 && status != http.StatusTooManyRequests {
				break
			}
		}
		if len(fetched) == 0 {
			http.NotFound(w, r)
			return
		}
		body = fetched
		s.setMarketCache(cacheKey, body)
	}
	trimmed := strings.TrimSpace(string(body))
	ct := http.DetectContentType(body)
	if strings.HasPrefix(trimmed, "<svg") || strings.Contains(trimmed[:min(len(trimmed), 256)], "<svg") {
		ct = "image/svg+xml; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(body)
}
