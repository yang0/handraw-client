package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"reflect"
	"strings"
	"sync"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func dataRoot() string { return appdir.Root() }

func (s *Server) routes() {
	m := http.NewServeMux()
	s.mux = m

	// boot + events
	m.HandleFunc("GET /api/boot", s.h(s.boot))
	m.HandleFunc("GET /api/events", s.events.serve)

	// resources (local pack + my own + website community protected catalog #162)
	m.HandleFunc("GET /api/resources/summary", s.h(s.resSummary))
	m.HandleFunc("GET /api/resources/community", s.h(s.resCommunity))
	m.HandleFunc("GET /api/resources/ranking", s.h(s.resRanking))
	m.HandleFunc("POST /api/resources/community/{code}/unlock", s.h(s.resCommunityUnlock))
	m.HandleFunc("GET /api/resources/styles", s.h(s.resStyles))
	m.HandleFunc("GET /api/resources/styles/{id}", s.h(s.resStyle))
	m.HandleFunc("GET /api/resources/styles/{id}/similar", s.h(s.resSimilar))
	m.HandleFunc("GET /api/resources/layouts", s.h(s.resLayouts))
	m.HandleFunc("GET /api/resources/colors", s.h(s.resColors))
	m.HandleFunc("GET /api/resources/tones", s.h(s.resTones))
	m.HandleFunc("GET /api/resources/assets", s.h(s.resAssets))
	m.HandleFunc("GET /api/resources/random", s.h(s.resRandom))

	// extensible galleries (built-in + pack/personal JSON + plugin-contributed + market) (#48, #122)
	m.HandleFunc("GET /api/galleries", s.h(s.galleryList))
	m.HandleFunc("GET /api/galleries/market", s.h(s.galleryMarketList))
	m.HandleFunc("POST /api/galleries/market/sources", s.h(s.galleryMarketAddSource))
	m.HandleFunc("DELETE /api/galleries/market/sources/{id}", s.h(s.galleryMarketRemoveSource))
	m.HandleFunc("POST /api/galleries/market/install", s.h(s.galleryPacksInstall))
	m.HandleFunc("POST /api/galleries/market/{id}/uninstall", s.h(s.galleryPackUninstall))
	m.HandleFunc("GET /api/galleries/packs", s.h(s.galleryPacksList))
	m.HandleFunc("POST /api/galleries/packs/install", s.h(s.galleryPacksInstall))
	m.HandleFunc("POST /api/galleries/packs/{id}/uninstall", s.h(s.galleryPackUninstall))
	m.HandleFunc("GET /api/galleries/{kind}/items", s.h(s.galleryItems))
	m.HandleFunc("GET /api/galleries/{kind}/items/{id}", s.h(s.galleryItem))
	m.HandleFunc("GET /api/galleries/{kind}/items/{id}/image", s.observeMedia("GET /api/galleries/image", s.galleryItemImage))
	m.HandleFunc("POST /api/galleries/{kind}/items/{id}/materialize", s.h(s.galleryItemMaterialize))
	m.HandleFunc("GET /api/host/models", s.h(s.hostModelsList))
	m.HandleFunc("POST /api/host/models/chat", s.h(s.hostModelsChat))
	m.HandleFunc("GET /api/host/skills", s.h(s.hostSkillsList))
	m.HandleFunc("GET /api/host/skills/{id}", s.h(s.hostSkillGet))
	m.HandleFunc("POST /api/host/pick-directory", s.h(s.hostPickDirectory))
	m.HandleFunc("POST /api/host/galleries/register", s.h(s.hostGalleryRegister))
	m.HandleFunc("DELETE /api/host/galleries/{kind}", s.h(s.hostGalleryUnregister))

	m.HandleFunc("GET /files/pack/", s.observeMedia("GET /files/pack", s.filePack))
	m.HandleFunc("GET /files/local", s.observeMedia("GET /files/local", s.fileLocal))
	m.HandleFunc("GET /files/vault-asset", s.observeMedia("GET /files/vault-asset", s.fileVaultAsset))
	m.HandleFunc("GET /files/hmark-preview", s.observeMedia("GET /files/hmark-preview", s.fileHmarkPreview))
	m.HandleFunc("GET /files/remote", s.observeMedia("GET /files/remote", s.fileRemote))
	m.HandleFunc("GET /files/plugin/{id}/", s.observeMedia("GET /files/plugin", s.filePlugin))
	m.HandleFunc("GET /files/dsh-client/{id}", s.observeMedia("GET /files/dsh-client", s.dshClientFile))
	m.HandleFunc("GET /files/market-icon", s.observeMedia("GET /files/market-icon", s.marketIcon))

	// my styles / layouts / recipes / custom asset categories / layout strategies
	m.HandleFunc("GET /api/mine/asset-categories", s.h(s.mineAssetCategoriesList))
	m.HandleFunc("POST /api/mine/asset-categories", s.h(s.mineAssetCategorySave))
	m.HandleFunc("DELETE /api/mine/asset-categories/{key}", s.h(s.mineAssetCategoryDelete))
	m.HandleFunc("GET /api/mine/layout-strategies", s.h(s.listLayoutStrategies))
	m.HandleFunc("POST /api/mine/layout-strategies", s.h(s.upsertLayoutStrategy))
	m.HandleFunc("DELETE /api/mine/layout-strategies/{id}", s.h(s.deleteLayoutStrategy))
	m.HandleFunc("GET /api/mine/{kind}", s.h(s.mineList))
	m.HandleFunc("POST /api/mine/{kind}", s.h(s.minePut))
	m.HandleFunc("POST /api/mine/assets/batch-delete", s.h(s.mineAssetsBatchDelete))
	m.HandleFunc("DELETE /api/mine/{kind}/{id}", s.h(s.mineDelete))
	m.HandleFunc("POST /api/mine/sync", s.h(s.mineSync))
	m.HandleFunc("POST /api/mine/recipes/sync", s.h(s.mineRecipesSync))
	m.HandleFunc("POST /api/mine/{kind}/{id}/publish", s.h(s.minePublish))
	m.HandleFunc("POST /api/mine/analyze", s.h(s.mineAnalyze))
	m.HandleFunc("POST /api/mine/suggest-name", s.h(s.mineSuggestName))
	m.HandleFunc("POST /api/mine/upload", s.h(s.uploadImage))

	// unified asset kits (#649)
	m.HandleFunc("GET /api/asset-kits", s.h(s.assetKitList))
	m.HandleFunc("POST /api/asset-kits", s.h(s.assetKitSave))
	m.HandleFunc("GET /api/asset-kits/{id}", s.h(s.assetKitGet))
	m.HandleFunc("DELETE /api/asset-kits/{id}", s.h(s.assetKitDelete))
	m.HandleFunc("POST /api/asset-kits/{id}/duplicate", s.h(s.assetKitDuplicate))
	m.HandleFunc("POST /api/asset-kits/{id}/switch-style", s.h(s.assetKitSwitchStyle))
	m.HandleFunc("POST /api/asset-kits/dialogue-status", s.h(s.assetDialogueStatus))
	m.HandleFunc("POST /api/asset-kits/{id}/voice-design", s.h(s.assetVoiceDesign))
	m.HandleFunc("POST /api/asset-kits/{id}/items", s.h(s.assetKitUpsertItem))
	m.HandleFunc("POST /api/asset-kits/{id}/items/delete", s.h(s.assetKitDeleteItem))
	m.HandleFunc("POST /api/asset-kits/{id}/items/merge", s.h(s.mergeKitAsset))
	m.HandleFunc("POST /api/asset-kits/{id}/items/transfer", s.h(s.assetKitTransferItem))
	m.HandleFunc("GET /api/asset-kits/{id}/export", s.h(s.assetKitExport))
	m.HandleFunc("POST /api/asset-kits/import", s.h(s.assetKitImport))
	m.HandleFunc("POST /api/asset-kits/architect", s.h(s.assetKitArchitect))
	m.HandleFunc("POST /api/asset-kits/ai-assist", s.h(s.assetKitAIAssist))
	m.HandleFunc("POST /api/asset-kits/{id}/batch-generate/start", s.h(s.assetKitBatchGenStart))
	m.HandleFunc("GET /api/asset-kits/{id}/batch-generate/status", s.h(s.assetKitBatchGenStatus))
	m.HandleFunc("POST /api/asset-kits/{id}/batch-generate/stop", s.h(s.assetKitBatchGenStop))
	m.HandleFunc("POST /api/asset-kits/{id}/batch-design/start", s.h(s.assetKitBatchDesignStart))
	m.HandleFunc("GET /api/asset-kits/{id}/batch-design/status", s.h(s.assetKitBatchDesignStatus))
	m.HandleFunc("POST /api/asset-kits/{id}/batch-design/stop", s.h(s.assetKitBatchDesignStop))
	m.HandleFunc("POST /api/asset-kits/{id}/characters/{charId}/rescan", s.h(s.assetKitRescanCharacter))

	// universal agent core (#849)
	m.HandleFunc("GET /api/agent/profiles", s.h(s.agentProfilesList))
	m.HandleFunc("POST /api/agent/run", s.h(s.agentRun))
	m.HandleFunc("POST /api/agent/approval", s.h(s.agentApproval))
	m.HandleFunc("GET /api/agent/sessions", s.h(s.agentSessionsList))
	m.HandleFunc("GET /api/agent/sessions/{id}", s.h(s.agentSessionGet))
	m.HandleFunc("PUT /api/agent/sessions/{id}", s.h(s.agentSessionPut))
	m.HandleFunc("DELETE /api/agent/sessions/{id}", s.h(s.agentSessionDelete))

	// Writer Distiller personas & style SKILL.md workbench (#879)
	m.HandleFunc("GET /api/writers", s.h(s.writersList))
	m.HandleFunc("POST /api/writers/ai-bootstrap", s.h(s.writersAIBootstrap))
	m.HandleFunc("POST /api/writers", s.h(s.writersCreate))
	m.HandleFunc("GET /api/writers/{id}", s.h(s.writersGet))
	m.HandleFunc("PATCH /api/writers/{id}", s.h(s.writersPatch))
	m.HandleFunc("DELETE /api/writers/{id}", s.h(s.writersDelete))
	m.HandleFunc("POST /api/writers/{id}/samples", s.h(s.writersSampleAdd))
	m.HandleFunc("DELETE /api/writers/{id}/samples/{sampleId}", s.h(s.writersSampleDelete))
	m.HandleFunc("POST /api/writers/{id}/compile", s.h(s.writersCompile))
	m.HandleFunc("POST /api/writers/{id}/rollback", s.h(s.writersRollback))
	m.HandleFunc("POST /api/writers/{id}/audition", s.h(s.writersAudition))
	m.HandleFunc("POST /api/writers/{id}/calibrate", s.h(s.writersCalibrate))
	m.HandleFunc("POST /api/writers/{id}/ai-benchmarks", s.h(s.writersAIBenchmarks))

	// chat + skills (#58, #60, #69)
	m.HandleFunc("GET /api/skills", s.h(s.skillList))
	m.HandleFunc("GET /api/skills/market", s.h(s.skillMarketList))
	m.HandleFunc("POST /api/skills/market/sources", s.h(s.skillMarketAddSource))
	m.HandleFunc("DELETE /api/skills/market/sources/{id}", s.h(s.skillMarketRemoveSource))
	m.HandleFunc("POST /api/skills/market/install", s.h(s.skillMarketInstall))
	m.HandleFunc("GET /api/skills/discover", s.h(s.skillDiscover))
	m.HandleFunc("POST /api/skills/import-local", s.h(s.skillImportLocal))
	m.HandleFunc("POST /api/skills/install", s.h(s.skillInstall))
	m.HandleFunc("POST /api/skills/smart-analyze", s.h(s.skillSmartAnalyze))
	m.HandleFunc("POST /api/skills/smart-commit", s.h(s.skillSmartCommit))
	m.HandleFunc("POST /api/skills/organize/preview", s.h(s.skillOrganizePreview))
	m.HandleFunc("POST /api/skills/organize/apply", s.h(s.skillOrganizeApply))
	m.HandleFunc("PATCH /api/skills/suites/{suiteId}", s.h(s.skillSuitePatch))
	m.HandleFunc("DELETE /api/skills/suites/{suiteId}", s.h(s.skillSuiteRemove))
	m.HandleFunc("POST /api/skills/check-updates", s.h(s.skillCheckUpdates))
	m.HandleFunc("POST /api/skills/{id}/update", s.h(s.skillUpdate))
	m.HandleFunc("PATCH /api/skills/{id}", s.h(s.skillPatch))
	m.HandleFunc("DELETE /api/skills/{id}", s.h(s.skillRemove))
	m.HandleFunc("GET /api/mcp/servers", s.h(s.mcpList))
	m.HandleFunc("GET /api/mcp/discover", s.h(s.mcpDiscover))
	m.HandleFunc("POST /api/mcp/servers", s.h(s.mcpUpsert))
	m.HandleFunc("POST /api/mcp/servers/import", s.h(s.mcpImport))
	m.HandleFunc("DELETE /api/mcp/servers/{id}", s.h(s.mcpDelete))
	m.HandleFunc("POST /api/mcp/servers/{id}/probe", s.h(s.mcpProbe))

	// create
	m.HandleFunc("POST /api/prompt", s.h(s.buildPrompt))
	m.HandleFunc("POST /api/prompt/expand", s.h(s.expandTheme))
	m.HandleFunc("POST /api/create/inspiration-themes", s.h(s.createInspirationThemes))
	m.HandleFunc("POST /api/create/cast-character", s.h(s.createCastCharacter))
	m.HandleFunc("GET /api/models", s.h(s.models))
	m.HandleFunc("POST /api/quote", s.h(s.quote))
	m.HandleFunc("POST /api/generate", s.h(s.generate))
	m.HandleFunc("POST /api/studio/chat-plan", s.h(s.studioChatPlan))
	m.HandleFunc("POST /api/series/plan", s.h(s.seriesPlan))
	m.HandleFunc("POST /api/article/plan", s.h(s.articlePlan))
	m.HandleFunc("POST /api/article/recommend-styles", s.h(s.articleRecommendStyles))
	m.HandleFunc("POST /api/article/edit", s.h(s.articleEdit))
	m.HandleFunc("POST /api/article/humanize", s.h(s.articleHumanize))
	m.HandleFunc("POST /api/article/ai-approval", s.h(s.articleAIApproval))
	m.HandleFunc("POST /api/article/compact", s.h(s.articleCompact))
	m.HandleFunc("GET /api/article/ai-sessions", s.h(s.articleAISessionsList))
	m.HandleFunc("GET /api/article/ai-sessions/{id}", s.h(s.articleAISessionGet))
	m.HandleFunc("PUT /api/article/ai-sessions/{id}", s.h(s.articleAISessionPut))
	m.HandleFunc("DELETE /api/article/ai-sessions/{id}", s.h(s.articleAISessionDelete))
	m.HandleFunc("POST /api/article/typeset", s.h(s.articleTypeset))
	m.HandleFunc("POST /api/article/import", s.h(s.articleImport))
	m.HandleFunc("POST /api/article/export", s.h(s.articleExport))
	m.HandleFunc("GET /api/article/vault/tree", s.h(s.articleVaultTree))
	m.HandleFunc("GET /api/article/vault/rules", s.h(s.articleVaultRules))
	m.HandleFunc("POST /api/article/vault/init-agents", s.h(s.articleVaultInitAgents))
	m.HandleFunc("POST /api/article/vault/root", s.h(s.articleVaultSetRoot))
	m.HandleFunc("POST /api/article/vault/vaults", s.h(s.articleVaultAdd))
	m.HandleFunc("DELETE /api/article/vault/vaults", s.h(s.articleVaultRemove))
	m.HandleFunc("GET /api/article/vault/file", s.h(s.articleVaultReadFile))
	m.HandleFunc("GET /api/article/vault/preview", s.h(s.articleVaultPreviewFile))
	m.HandleFunc("PUT /api/article/vault/file", s.h(s.articleVaultWriteFile))
	m.HandleFunc("PUT /api/article/vault/meta", s.h(s.articleVaultWriteMeta))
	m.HandleFunc("POST /api/article/vault/import-image", s.h(s.articleVaultImportImage))
	m.HandleFunc("POST /api/article/vault/import-viral", s.h(s.articleVaultImportViral))
	m.HandleFunc("GET /api/article/vault/hmark-recent", s.h(s.articleVaultHmarkRecent))
	m.HandleFunc("POST /api/article/vault/inspect-hmark", s.h(s.articleVaultInspectHmark))
	m.HandleFunc("POST /api/article/vault/import-hmark", s.h(s.articleVaultImportHmark))
	m.HandleFunc("DELETE /api/article/vault/file", s.h(s.articleVaultDeleteFile))
	m.HandleFunc("POST /api/article/vault/mkdir", s.h(s.articleVaultMkdir))
	m.HandleFunc("POST /api/article/vault/rename", s.h(s.articleVaultRename))
	m.HandleFunc("POST /api/article/vault/duplicate", s.h(s.articleVaultDuplicate))
	m.HandleFunc("DELETE /api/article/vault/dir", s.h(s.articleVaultDeleteDir))
	m.HandleFunc("POST /api/article/vault/reveal", s.h(s.articleVaultReveal))
	m.HandleFunc("GET /api/article/vault/links", s.h(s.articleVaultLinks))
	m.HandleFunc("POST /api/article/vault/links/linkify", s.h(s.articleVaultLinkify))

	// Article-owned universal novel import, adaptive chapter splitting, book dashboard & canvas writeback (#656, #657, #658)
	m.HandleFunc("POST /api/article/novel/preview-split", s.h(s.articleNovelPreviewSplit))
	m.HandleFunc("POST /api/article/novel/preview-chapter", s.h(s.articleNovelPreviewChapter))
	m.HandleFunc("POST /api/article/novel/ai-detect-split", s.h(s.articleNovelAIDetectSplit))
	m.HandleFunc("POST /api/article/novel/commit-import", s.h(s.articleNovelCommitImport))
	m.HandleFunc("GET /api/article/novel/books", s.h(s.articleNovelListBooks))
	m.HandleFunc("GET /api/article/novel/book", s.h(s.articleNovelGetBook))
	m.HandleFunc("POST /api/article/novel/book-meta", s.h(s.articleNovelUpdateBookMeta))
	m.HandleFunc("POST /api/article/novel/extract-chapters", s.h(s.articleNovelExtractChapters))
	m.HandleFunc("POST /api/article/novel/merge-chapter", s.h(s.articleNovelMergeChapter))
	m.HandleFunc("POST /api/article/novel/split-chapter", s.h(s.articleNovelSplitChapter))
	m.HandleFunc("POST /api/article/novel/sync-chapter-status", s.h(s.articleNovelSyncChapterStatus))
	m.HandleFunc("GET /api/article/novel/legacy-status", s.h(s.articleNovelLegacyStatus))
	m.HandleFunc("POST /api/article/novel/migrate-legacy", s.h(s.articleNovelMigrateLegacy))

	// Standalone Novel Studio (standalone local project dirs, volume/chapter tree, reader, rewrite, rolling asset scan) (#660-#664)
	m.HandleFunc("GET /api/novel-studio/projects", s.h(s.novelStudioListProjects))
	m.HandleFunc("POST /api/novel-studio/projects/create", s.h(s.novelStudioCreateProject))
	m.HandleFunc("POST /api/novel-studio/projects/open", s.h(s.novelStudioOpenProject))
	m.HandleFunc("DELETE /api/novel-studio/projects", s.h(s.novelStudioRemoveProject))
	m.HandleFunc("POST /api/novel-studio/projects/meta", s.h(s.novelStudioUpdateMeta))
	m.HandleFunc("POST /api/novel-studio/projects/reveal", s.h(s.novelStudioReveal))
	m.HandleFunc("GET /api/novel-studio/tree", s.h(s.novelStudioGetTree))
	m.HandleFunc("POST /api/novel-studio/volumes/create", s.h(s.novelStudioCreateVolume))
	m.HandleFunc("POST /api/novel-studio/volumes/rename", s.h(s.novelStudioRenameVolume))
	m.HandleFunc("POST /api/novel-studio/import/commit", s.h(s.novelStudioCommitImport))
	m.HandleFunc("GET /api/novel-studio/chapter/read", s.h(s.novelStudioReadChapter))
	m.HandleFunc("PUT /api/novel-studio/chapter/reader-look", s.h(s.saveReaderLook))
	m.HandleFunc("PUT /api/novel-studio/chapter/original", s.h(s.novelStudioSaveOriginal))
	m.HandleFunc("POST /api/novel-studio/reading-state", s.h(s.novelStudioSaveReadingState))
	m.HandleFunc("POST /api/novel-studio/chapter/sync-status", s.h(s.novelStudioSyncChapterStatus))
	m.HandleFunc("POST /api/novel-studio/migrate-article-book", s.h(s.novelStudioMigrateFromArticleBook))
	m.HandleFunc("POST /api/novel-studio/adaptations/create", s.h(s.novelStudioCreateAdaptation))
	m.HandleFunc("GET /api/novel-studio/skills", s.h(s.novelStudioListSkills))
	m.HandleFunc("PUT /api/novel-studio/adaptations/recipe", s.h(s.novelStudioSaveRecipe))
	m.HandleFunc("PUT /api/novel-studio/chapter/adaptation", s.h(s.novelStudioSaveAdaptation))
	m.HandleFunc("POST /api/novel-studio/adaptations/bundle", s.h(s.novelStudioCreateBundle))
	m.HandleFunc("POST /api/novel-studio/rewrite/one", s.h(s.novelStudioRewriteOne))
	m.HandleFunc("POST /api/novel-studio/rewrite/one/stream", s.novelStudioRewriteOneStream)
	m.HandleFunc("POST /api/novel-studio/rewrite/batch/start", s.h(s.novelStudioBatchRewriteStart))
	m.HandleFunc("GET /api/novel-studio/rewrite/batch/status", s.h(s.novelStudioBatchRewriteStatus))
	m.HandleFunc("POST /api/novel-studio/rewrite/batch/stop", s.h(s.novelStudioBatchRewriteStop))
	m.HandleFunc("POST /api/novel-studio/assets/scan/start", s.h(s.novelStudioAssetScanStart))
	m.HandleFunc("GET /api/novel-studio/assets/scan/status", s.h(s.novelStudioAssetScanStatus))
	m.HandleFunc("POST /api/novel-studio/assets/scan/stop", s.h(s.novelStudioAssetScanStop))
	m.HandleFunc("GET /api/novel-studio/assets/scan/last", s.h(s.novelStudioAssetScanLast))
	m.HandleFunc("POST /api/novel-studio/assets/sync", s.h(s.novelStudioSyncAssets))
	m.HandleFunc("POST /api/novel-studio/assets/scan/apply", s.h(s.novelStudioAssetScanApply))
	m.HandleFunc("POST /api/novel-studio/assets/scan/design-one", s.h(s.novelStudioAssetScanDesignOne))
	m.HandleFunc("POST /api/novel-studio/art-bible/generate", s.h(s.novelStudioGenerateArtBible))
	m.HandleFunc("POST /api/novel-studio/chapters/match-assets", s.h(s.novelStudioChaptersMatchAssets))

	m.HandleFunc("POST /api/canvas/assistant", s.h(s.canvasAssistant))
	m.HandleFunc("POST /api/canvas/architect", s.h(s.canvasArchitect))
	m.HandleFunc("POST /api/canvas/architect/fill", s.h(s.canvasArchitectFill))
	m.HandleFunc("POST /api/canvas/custom-node/design", s.h(s.canvasCustomNodeDesign))
	m.HandleFunc("POST /api/canvas/custom-node/run", s.h(s.canvasCustomNodeRun))
	m.HandleFunc("POST /api/canvas/table/parse", s.h(s.canvasTableParse))
	m.HandleFunc("POST /api/canvas/table/extract", s.h(s.canvasTableExtract))
	m.HandleFunc("POST /api/canvas/sheet-jobs/start", s.h(s.canvasSheetJobStart))
	m.HandleFunc("GET /api/canvas/sheet-jobs/{id}", s.h(s.canvasSheetJobGet))
	m.HandleFunc("POST /api/canvas/sheet-jobs/{id}/pause", s.h(s.canvasSheetJobPause))
	m.HandleFunc("POST /api/canvas/sheet-jobs/{id}/resume", s.h(s.canvasSheetJobResume))
	m.HandleFunc("POST /api/canvas/sheet-jobs/{id}/stop", s.h(s.canvasSheetJobStop))
	m.HandleFunc("POST /api/canvas/sheet/export", s.h(s.canvasSheetExport))
	m.HandleFunc("POST /api/canvas/sheet/ai-filenames", s.h(s.canvasSheetAIFilenames))
	m.HandleFunc("POST /api/canvas/copy", s.h(s.canvasCopy))
	m.HandleFunc("POST /api/canvas/auto-title", s.h(s.canvasAutoTitle))
	// Xiaohongshu batch workflow: personas, topic queues, resumable runner (#259)
	m.HandleFunc("GET /api/canvas/personas", s.h(s.canvasPersonaList))
	m.HandleFunc("POST /api/canvas/personas", s.h(s.canvasPersonaSave))
	m.HandleFunc("DELETE /api/canvas/personas/{id}", s.h(s.canvasPersonaDelete))
	m.HandleFunc("POST /api/canvas/topics/generate", s.h(s.canvasTopicsGenerate))
	m.HandleFunc("POST /api/canvas/topics/export-file", s.h(s.canvasTopicsExportFile))
	m.HandleFunc("POST /api/canvas/topics/import-file", s.h(s.canvasTopicsImportFile))
	m.HandleFunc("GET /api/canvas/batches", s.h(s.canvasBatchList))
	m.HandleFunc("POST /api/canvas/batch/start", s.h(s.canvasBatchStart))
	m.HandleFunc("POST /api/canvas/batch/autopilot", s.h(s.canvasBatchAutopilot))
	m.HandleFunc("GET /api/canvas/batch/{id}", s.h(s.canvasBatchGet))
	m.HandleFunc("POST /api/canvas/batch/{id}/pause", s.h(s.canvasBatchPause))
	m.HandleFunc("POST /api/canvas/batch/{id}/resume", s.h(s.canvasBatchResume))
	m.HandleFunc("POST /api/canvas/batch/{id}/cancel", s.h(s.canvasBatchCancel))
	m.HandleFunc("PATCH /api/canvas/batch/{id}/items", s.h(s.canvasBatchPatchItems))
	m.HandleFunc("POST /api/canvas/batch/{id}/replan", s.h(s.canvasBatchReplan))
	m.HandleFunc("PATCH /api/canvas/batch/{id}/chapter", s.h(s.canvasBatchRefreshChapter))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/plan", s.h(s.canvasBatchPlanTopic))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/run", s.h(s.canvasBatchRunTopic))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/slides/{slideIndex}/plan", s.h(s.canvasBatchPlanSlide))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/slides/{slideIndex}/generate", s.h(s.canvasBatchGenerateSlide))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/slides/insert", s.h(s.canvasBatchInsertSlide))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/slides/{slideIndex}/split", s.h(s.canvasBatchSplitSlide))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/slides/batch-patch", s.h(s.canvasBatchPatchSlidePrompts))
	m.HandleFunc("POST /api/canvas/batch/{id}/items/{topicId}/retry", s.h(s.canvasBatchRetryTopic))
	m.HandleFunc("POST /api/canvas/batch/{id}/export-all", s.h(s.canvasBatchExportAll))
	m.HandleFunc("POST /api/canvas/batch/{id}/export-longstrip", s.h(s.canvasBatchExportLongstrip))
	// Novel promo workflow: novel analysis, million-word book indexer, consistency bible, anchor sheets (#310, #312)
	m.HandleFunc("GET /api/canvas/novel/books", s.h(s.canvasNovelBookList))
	m.HandleFunc("POST /api/canvas/novel/books/import", s.h(s.canvasNovelBookImport))
	m.HandleFunc("GET /api/canvas/novel/books/{id}", s.h(s.canvasNovelBookGet))
	m.HandleFunc("PATCH /api/canvas/novel/books/{id}", s.h(s.canvasNovelBookPatch))
	m.HandleFunc("DELETE /api/canvas/novel/books/{id}", s.h(s.canvasNovelBookDelete))
	m.HandleFunc("POST /api/canvas/novel/books/{id}/slice", s.h(s.canvasNovelBookSlice))
	m.HandleFunc("POST /api/canvas/novel/books/{id}/segments/batch-read", s.h(s.canvasNovelBookSegmentsBatchRead))
	m.HandleFunc("POST /api/canvas/novel/books/{id}/segments/batch-update", s.h(s.canvasNovelBookSegmentsBatchUpdate))
	m.HandleFunc("GET /api/canvas/novel/bibles", s.h(s.canvasNovelBibleList))
	m.HandleFunc("POST /api/canvas/novel/bibles", s.h(s.canvasNovelBibleSave))
	m.HandleFunc("DELETE /api/canvas/novel/bibles/{id}", s.h(s.canvasNovelBibleDelete))
	m.HandleFunc("POST /api/canvas/novel/bible/batch-plan", s.h(s.canvasNovelBibleBatchPlan))
	m.HandleFunc("POST /api/canvas/novel/bible/batch-apply", s.h(s.canvasNovelBibleBatchApply))
	m.HandleFunc("POST /api/canvas/novel/bible/batch-advise", s.h(s.canvasNovelBibleBatchAdvise))
	m.HandleFunc("POST /api/canvas/novel/chapters/decompose", s.h(s.canvasNovelChaptersDecompose))
	m.HandleFunc("GET /api/canvas/novel/projects", s.h(s.canvasNovelProjectList))
	m.HandleFunc("GET /api/canvas/novel/projects/{id}", s.h(s.canvasNovelProjectGet))
	m.HandleFunc("POST /api/canvas/novel/projects", s.h(s.canvasNovelProjectSave))
	m.HandleFunc("POST /api/canvas/novel/projects/{id}/sync-chapter", s.h(s.canvasNovelProjectSyncChapter))
	m.HandleFunc("POST /api/canvas/novel/projects/{id}/delete-asset", s.h(s.canvasNovelProjectDeleteAsset))
	m.HandleFunc("POST /api/canvas/novel/projects/{id}/switch-style", s.h(s.canvasNovelProjectSwitchStyle))
	m.HandleFunc("DELETE /api/canvas/novel/projects/{id}", s.h(s.canvasNovelProjectDelete))
	m.HandleFunc("GET /api/canvas/novel/series-overview", s.h(s.canvasNovelSeriesOverview))
	m.HandleFunc("POST /api/canvas/novel/series-delete", s.h(s.canvasNovelSeriesDelete))
	m.HandleFunc("POST /api/canvas/novel/series-rename", s.h(s.canvasNovelSeriesRename))
	m.HandleFunc("POST /api/canvas/novel/autopilot/start", s.h(s.canvasNovelAutopilotStart))
	m.HandleFunc("POST /api/canvas/novel/autopilot/stop", s.h(s.canvasNovelAutopilotStop))
	m.HandleFunc("GET /api/canvas/novel/autopilot/status", s.h(s.canvasNovelAutopilotStatus))
	m.HandleFunc("POST /api/canvas/novel/analyze", s.h(s.canvasNovelAnalyze))
	m.HandleFunc("POST /api/canvas/novel/asset-image", s.h(s.canvasNovelAssetImage))
	m.HandleFunc("POST /api/canvas/novel/asset-status", s.h(s.canvasNovelAssetStatus))
	// Novel promo motion-comic video synthesis & Volcengine Seed-TTS 2.0 (#340)
	m.HandleFunc("GET /api/canvas/novel/video/tasks", s.h(s.canvasVideoTasks))
	m.HandleFunc("POST /api/canvas/novel/video/stop", s.h(s.canvasStopVideoTask))
	m.HandleFunc("GET /api/canvas/novel/video/config", s.h(s.canvasNovelVideoConfig))
	m.HandleFunc("POST /api/canvas/novel/video/secret", s.h(s.canvasNovelVideoSecret))
	m.HandleFunc("POST /api/canvas/novel/video/design-voices", s.h(s.canvasNovelVideoDesignVoices))
	m.HandleFunc("GET /api/asset-kits/{id}/characters/{charId}/audition", s.h(s.lastCharacterAudition))
	m.HandleFunc("POST /api/canvas/novel/video/audition", s.h(s.canvasNovelVideoAudition))
	m.HandleFunc("GET /api/canvas/novel/video/{batchId}/{topicId}", s.h(s.canvasNovelVideoGet))
	m.HandleFunc("PUT /api/canvas/novel/video/{batchId}/{topicId}", s.h(s.canvasNovelVideoPut))
	m.HandleFunc("POST /api/canvas/novel/video/plan", s.h(s.canvasNovelVideoPlan))
	m.HandleFunc("POST /api/canvas/novel/video/direct-audio", s.h(s.canvasNovelVideoDirectAudio))
	m.HandleFunc("POST /api/canvas/novel/video/tts", s.h(s.canvasNovelVideoTTS))
	m.HandleFunc("POST /api/canvas/novel/video/render", s.h(s.canvasNovelVideoRender))
	m.HandleFunc("POST /api/canvas/novel/video/script-media", s.h(s.canvasScriptMedia))
	m.HandleFunc("POST /api/images/import", s.h(s.uploadImage))

	// docs: articles, canvases (+ sync)
	m.HandleFunc("GET /api/canvas/projects", s.h(s.canvasProjectsGet))
	m.HandleFunc("POST /api/canvas/projects/select", s.h(s.canvasProjectsSelect))
	m.HandleFunc("DELETE /api/canvas/projects", s.h(s.canvasProjectsRemove))
	m.HandleFunc("GET /api/docs/{kind}", s.h(s.docList))
	m.HandleFunc("GET /api/docs/{kind}/{id}", s.h(s.docGet))
	m.HandleFunc("PUT /api/docs/{kind}/{id}", s.h(s.docPut))
	m.HandleFunc("DELETE /api/docs/{kind}/{id}", s.h(s.docDelete))
	m.HandleFunc("POST /api/canvas/sync", s.h(s.canvasSync))

	// works
	// posts (#164): finished social notes (images + copy)
	m.HandleFunc("GET /api/posts", s.h(s.postList))
	m.HandleFunc("POST /api/posts", s.h(s.postCreate))
	m.HandleFunc("POST /api/posts/assemble", s.h(s.postAssemble))
	m.HandleFunc("GET /api/posts/{id}", s.h(s.postGet))
	m.HandleFunc("PUT /api/posts/{id}", s.h(s.postUpdate))
	m.HandleFunc("DELETE /api/posts/{id}", s.h(s.postDelete))
	m.HandleFunc("POST /api/posts/{id}/export", s.h(s.postExport))
	m.HandleFunc("GET /api/works", s.h(s.works))
	m.HandleFunc("GET /api/works/org", s.h(s.worksOrg))
	m.HandleFunc("GET /api/works/ids", s.h(s.worksIDs))
	m.HandleFunc("GET /api/works/missing", s.h(s.worksMissingList))
	m.HandleFunc("POST /api/works/missing/relocate", s.h(s.worksMissingRelocate))
	m.HandleFunc("POST /api/works/missing/refetch", s.h(s.worksMissingRefetch))
	m.HandleFunc("GET /api/works/trash", s.h(s.worksTrashList))
	m.HandleFunc("POST /api/works/trash/purge", s.h(s.worksTrashPurge))
	m.HandleFunc("POST /api/works/collections", s.h(s.workCollectionCreate))
	m.HandleFunc("PATCH /api/works/collections/{id}", s.h(s.workCollectionUpdate))
	m.HandleFunc("DELETE /api/works/collections/{id}", s.h(s.workCollectionDelete))
	m.HandleFunc("POST /api/works/collections/{id}/items", s.h(s.workCollectionItems))
	m.HandleFunc("POST /api/works/batch-tags", s.h(s.worksBatchTags))
	m.HandleFunc("POST /api/works/batch-star", s.h(s.worksBatchStar))
	m.HandleFunc("POST /api/works/batch-export", s.h(s.worksBatchExport))
	m.HandleFunc("POST /api/works/ai-organize/plan", s.h(s.worksAIOrganizePlan))
	m.HandleFunc("POST /api/works/ai-organize/apply", s.h(s.worksAIOrganizeApply))
	m.HandleFunc("GET /api/works/{id}", s.h(s.work))
	m.HandleFunc("PATCH /api/works/{id}", s.h(s.workPatch))
	m.HandleFunc("DELETE /api/works/{id}", s.h(s.workDelete))
	m.HandleFunc("POST /api/works/{id}/images/{imageId}/cover", s.h(s.workImageSetCover))
	m.HandleFunc("DELETE /api/works/{id}/images/{imageId}", s.h(s.workImageDelete))
	m.HandleFunc("POST /api/works/batch-delete", s.h(s.worksBatchDelete))
	m.HandleFunc("POST /api/works/restore", s.h(s.worksRestore))
	m.HandleFunc("POST /api/works/open-trash", s.h(s.workOpenTrash))
	m.HandleFunc("POST /api/works/{id}/publish", s.h(s.workPublish))
	m.HandleFunc("POST /api/works/{id}/export", s.h(s.workExport))
	m.HandleFunc("POST /api/works/{id}/refetch", s.h(s.workRefetch))
	m.HandleFunc("POST /api/works/reveal-dir", s.h(s.workRevealDir))
	m.HandleFunc("POST /api/works/{id}/reveal", s.h(s.workReveal))
	m.HandleFunc("POST /api/images/{id}/retry", s.h(s.imageRetry))
	m.HandleFunc("POST /api/images/{id}/cancel", s.h(s.imageCancel))
	m.HandleFunc("POST /api/images/{id}/copy", s.h(s.imageCopy))
	m.HandleFunc("POST /api/images/save", s.h(s.imageSave))
	m.HandleFunc("POST /api/images/save-batch", s.h(s.imageSaveBatch))
	m.HandleFunc("GET /api/images/export-download", s.imageExportDownload)
	// wallpaper 5-device suite mockup compositor & lossless resolution pack exporter (#994)
	m.HandleFunc("POST /api/wallpaper/mockup", s.h(s.wallpaperMockup))
	m.HandleFunc("POST /api/wallpaper/export", s.h(s.wallpaperExport))
	m.HandleFunc("GET /api/queue", s.h(s.queue))

	// inspirations vault, AI organize, custom folders, prompt unlock & Chrome clipper (#73, #88, #99)
	m.HandleFunc("GET /api/inspirations", s.h(s.inspirationsList))
	m.HandleFunc("POST /api/inspirations", s.h(s.inspirationsCreate))
	m.HandleFunc("POST /api/inspirations/fetch-url", s.h(s.inspirationsFetchURL))
	m.HandleFunc("POST /api/inspirations/folders", s.h(s.inspirationsFolderCreate))
	m.HandleFunc("PATCH /api/inspirations/folders", s.h(s.inspirationsFolderRename))
	m.HandleFunc("DELETE /api/inspirations/folders", s.h(s.inspirationsFolderDelete))
	m.HandleFunc("POST /api/inspirations/batch-folder", s.h(s.inspirationsBatchFolder))
	m.HandleFunc("POST /api/inspirations/batch-delete", s.h(s.inspirationsBatchDelete))
	m.HandleFunc("PATCH /api/inspirations/{id}", s.h(s.inspirationsPatch))
	m.HandleFunc("DELETE /api/inspirations/{id}", s.h(s.inspirationsDelete))
	m.HandleFunc("GET /api/inspirations/clip/ping", s.h(s.inspirationsClipPing))
	m.HandleFunc("POST /api/remix/plan", s.h(s.planRemix))
	m.HandleFunc("POST /api/remix/refine", s.h(s.refineRemix))
	m.HandleFunc("POST /api/remix/take", s.h(s.takeRemix))
	m.HandleFunc("POST /api/inspirations/clip/remix", s.h(s.clipRemix))
	m.HandleFunc("POST /api/inspirations/clip", s.h(s.inspirationsClip))
	m.HandleFunc("POST /api/inspirations/{id}/refetch-image", s.h(s.inspirationsRefetchImage))
	m.HandleFunc("POST /api/inspirations/{id}/organize", s.h(s.inspirationsOrganize))
	m.HandleFunc("POST /api/inspirations/{id}/reverse-prompt", s.h(s.inspirationsReversePrompt))
	m.HandleFunc("POST /api/inspirations/{id}/publish", s.h(s.inspirationsPublish))
	m.HandleFunc("POST /api/inspirations/sync-published", s.h(s.inspirationsSyncPublished))
	m.HandleFunc("POST /api/inspirations/materialize-refs", s.h(s.inspirationsMaterializeRefs))

	// local viral hits vault, screenshot OCR import, AI breakdown & benchmark account radar (#507, #513)
	m.HandleFunc("GET /api/viral", s.h(s.viralList))
	m.HandleFunc("GET /api/viral/cover", s.observeMedia("GET /api/viral/cover", s.viralCoverProxy))
	m.HandleFunc("GET /api/viral/video", s.observeMedia("GET /api/viral/video", s.viralVideoProxy))
	m.HandleFunc("GET /api/viral/media-download", s.viralMediaDownload)
	m.HandleFunc("POST /api/viral/prepare-media", s.h(s.viralPrepareMedia))
	m.HandleFunc("POST /api/viral/copy-media", s.h(s.viralCopyMedia))
	m.HandleFunc("POST /api/viral/drag-media", s.h(s.viralDragMedia))
	m.HandleFunc("POST /api/viral", s.h(s.viralCreate))
	m.HandleFunc("POST /api/viral/upload-image", s.h(s.viralUploadImage))
	m.HandleFunc("POST /api/viral/clip", s.h(s.viralClip))
	m.HandleFunc("POST /api/viral/clip/video", s.h(s.viralClipVideo))
	m.HandleFunc("POST /api/viral/youtube/prepare-stream", s.h(s.viralYouTubePrepareStream))
	m.HandleFunc("POST /api/viral/youtube/cache-mp4", s.h(s.viralYouTubeCacheMP4))
	m.HandleFunc("POST /api/viral/bilibili/cache-mp4", s.h(s.viralBilibiliCacheMP4))
	m.HandleFunc("POST /api/viral/wechat-channels/cache-mp4", s.h(s.viralWechatChannelsCacheMP4))
	m.HandleFunc("POST /api/viral/x/cache-mp4", s.h(s.viralXCacheMP4))
	m.HandleFunc("POST /api/viral/resolve-url", s.h(s.viralResolveURL))
	m.HandleFunc("POST /api/viral/ingest-url", s.h(s.viralIngestURL))
	m.HandleFunc("POST /api/viral/import-screenshot", s.h(s.viralImportScreenshot))
	m.HandleFunc("PATCH /api/viral/{id}", s.h(s.viralPatch))
	m.HandleFunc("DELETE /api/viral/{id}", s.h(s.viralDelete))
	m.HandleFunc("POST /api/viral/{id}/analyze", s.h(s.viralAnalyze))
	m.HandleFunc("POST /api/viral/{id}/open-remix", s.h(s.viralOpenRemix))
	m.HandleFunc("POST /api/viral/{id}/transcript/quote", s.h(s.viralTranscriptQuote))
	m.HandleFunc("GET /api/viral/{id}/transcript/status", s.h(s.viralTranscriptStatus))
	m.HandleFunc("POST /api/viral/{id}/transcript/extract", s.h(s.viralTranscriptExtract))
	m.HandleFunc("POST /api/viral/{id}/transcript/polish", s.h(s.viralTranscriptPolish))
	m.HandleFunc("POST /api/viral/{id}/transcript/export", s.h(s.viralTranscriptExport))
	m.HandleFunc("GET /api/viral/audio/history", s.h(s.viralAudioHistory))
	m.HandleFunc("GET /api/settings/asr", s.h(s.settingsGetASR))
	m.HandleFunc("PUT /api/settings/asr", s.h(s.settingsSaveASR))
	m.HandleFunc("POST /api/viral/translate", s.h(s.viralTranslate))
	m.HandleFunc("POST /api/viral/track-convert", s.h(s.viralTrackConvert))
	m.HandleFunc("GET /api/viral/radar/overview", s.h(s.viralRadarOverview))
	m.HandleFunc("GET /api/viral/accounts/dashboard", s.h(s.viralAccountsDashboard))
	m.HandleFunc("POST /api/viral/accounts/auto-detect", s.h(s.viralAccountsAutoDetect))
	m.HandleFunc("POST /api/viral/radar/accounts", s.h(s.viralRadarAddAccounts))
	m.HandleFunc("POST /api/viral/radar/accounts/batch", s.h(s.viralRadarBatchAccounts))
	m.HandleFunc("POST /api/viral/radar/accounts/ai-group", s.h(s.viralRadarAIGroupAccounts))
	m.HandleFunc("PATCH /api/viral/radar/accounts/{id}", s.h(s.viralRadarPatchAccount))
	m.HandleFunc("DELETE /api/viral/radar/accounts/{id}", s.h(s.viralRadarDeleteAccount))
	m.HandleFunc("POST /api/viral/ai-organize", s.h(s.viralAIOrganize))
	m.HandleFunc("POST /api/viral/synthesize", s.h(s.viralSynthesize))
	m.HandleFunc("GET /api/viral/resurface", s.h(s.viralResurface))
	m.HandleFunc("GET /api/viral/recall", s.h(s.viralRecall))
	m.HandleFunc("POST /api/viral/bookmarks/sync/start", s.h(s.viralBookmarksSyncStart))
	m.HandleFunc("GET /api/viral/bookmarks/sync/jobs", s.h(s.viralBookmarksSyncJobs))
	m.HandleFunc("GET /api/viral/bookmarks/worker/next", s.h(s.viralBookmarksWorkerNext))
	m.HandleFunc("POST /api/viral/bookmarks/worker/progress", s.h(s.viralBookmarksWorkerProgress))
	m.HandleFunc("POST /api/viral/bookmarks/worker/report", s.h(s.viralBookmarksWorkerReport))
	m.HandleFunc("POST /api/viral/radar/sync", s.h(s.viralRadarSync))
	m.HandleFunc("POST /api/viral/radar/sync/cancel", s.h(s.viralRadarCancelSync))
	m.HandleFunc("GET /api/viral/radar/posts", s.h(s.viralRadarListPosts))
	m.HandleFunc("DELETE /api/viral/radar/posts/{id}", s.h(s.viralRadarDeletePost))
	m.HandleFunc("POST /api/viral/radar/posts/read", s.h(s.viralRadarMarkRead))
	m.HandleFunc("POST /api/viral/radar/posts/ignore", s.h(s.viralRadarIgnorePosts))
	m.HandleFunc("POST /api/viral/radar/posts/{id}/save", s.h(s.viralRadarSavePostToVault))
	m.HandleFunc("GET /api/viral/radar/settings", s.h(s.viralRadarGetSettings))
	m.HandleFunc("PUT /api/viral/radar/settings", s.h(s.viralRadarSaveSettings))
	m.HandleFunc("POST /api/viral/radar/guard/resume", s.h(s.viralRadarResumeGuard))
	m.HandleFunc("POST /api/viral/radar/prune", s.h(s.viralRadarPrune))
	m.HandleFunc("GET /api/viral/radar/worker/next", s.h(s.viralRadarWorkerNext))
	m.HandleFunc("POST /api/viral/radar/worker/report", s.h(s.viralRadarWorkerReport))
	m.HandleFunc("POST /api/viral/radar/worker/auth-heartbeat", s.h(s.viralRadarWorkerAuthHeartbeat))
	// Isolated on-demand single-post full deep-fetch lane (#518)
	m.HandleFunc("GET /api/viral/deepfetch/jobs", s.h(s.viralDeepFetchListJobs))
	m.HandleFunc("POST /api/viral/radar/posts/{id}/deep-fetch", s.h(s.viralDeepFetchStart))
	m.HandleFunc("DELETE /api/viral/deepfetch/jobs/{id}", s.h(s.viralDeepFetchCancel))
	m.HandleFunc("GET /api/viral/deepfetch/worker/next", s.h(s.viralDeepFetchWorkerNext))
	m.HandleFunc("POST /api/viral/deepfetch/worker/progress", s.h(s.viralDeepFetchWorkerProgress))
	m.HandleFunc("POST /api/viral/deepfetch/worker/report", s.h(s.viralDeepFetchWorkerReport))

	// Cloud viral data relay proxy (#540, #915)
	m.HandleFunc("GET /api/viral/cloud/catalog", s.h(s.viralCloudCatalog))
	m.HandleFunc("GET /api/viral/cloud/balance", s.h(s.viralCloudBalance))
	// Deprecated: Viral Data Pass routes retained for backward compatibility (#915).
	m.HandleFunc("GET /api/viral/cloud/pass", s.h(s.viralCloudPass))
	m.HandleFunc("POST /api/viral/cloud/pass/slots", s.h(s.viralCloudPassBindSlot))
	m.HandleFunc("DELETE /api/viral/cloud/pass/slots/{slotId}", s.h(s.viralCloudPassUnbindSlot))
	m.HandleFunc("POST /api/viral/cloud/rank-preview", s.h(s.viralCloudRankPreview))
	m.HandleFunc("GET /api/viral/cloud/rank-cache", s.h(s.viralCloudRankCacheGet))
	m.HandleFunc("DELETE /api/viral/cloud/rank-cache", s.h(s.viralCloudRankCacheClear))
	m.HandleFunc("GET /api/viral/cloud/topic-cache", s.h(s.viralCloudTopicCacheGet))
	m.HandleFunc("DELETE /api/viral/cloud/topic-cache", s.h(s.viralCloudTopicCacheClear))
	m.HandleFunc("GET /api/viral/cloud/archive", s.h(s.viralCloudArchiveList))
	m.HandleFunc("GET /api/viral/cloud/archive/summary", s.h(s.viralCloudArchiveSummary))
	m.HandleFunc("GET /api/viral/cloud/archive/posts", s.h(s.viralCloudArchivePosts))
	m.HandleFunc("GET /api/viral/cloud/archive/post-history", s.h(s.viralCloudArchivePostHistory))
	m.HandleFunc("POST /api/viral/cloud/archive/cleanup", s.h(s.viralCloudArchiveCleanup))
	m.HandleFunc("GET /api/viral/cloud/archive/replay", s.h(s.viralCloudArchiveReplay))
	m.HandleFunc("GET /api/viral/cloud/archive/search", s.h(s.viralCloudArchiveSearch))
	m.HandleFunc("POST /api/viral/cloud/archive/pin", s.h(s.viralCloudArchivePin))
	m.HandleFunc("DELETE /api/viral/cloud/archive/item", s.h(s.viralCloudArchiveDelete))
	m.HandleFunc("GET /api/viral/cloud/history", s.h(s.viralCloudHistory))
	m.HandleFunc("GET /api/viral/cloud/history/{id}/snapshot", s.h(s.viralCloudHistorySnapshot))
	m.HandleFunc("POST /api/viral/cloud/quote", s.h(s.viralCloudQuote))
	m.HandleFunc("POST /api/viral/cloud/query", s.h(s.viralCloudQuery))
	m.HandleFunc("POST /api/viral/cloud/accounts", s.h(s.viralCloudAddAccount))
	m.HandleFunc("POST /api/viral/cloud/sync", s.h(s.viralCloudSync))
	m.HandleFunc("POST /api/viral/cloud/save-item", s.h(s.viralCloudSaveItem))
	m.HandleFunc("POST /api/viral/cloud/open-item", s.h(s.viralCloudOpenItem))
	m.HandleFunc("POST /api/viral/cloud/post-detail", s.h(s.viralCloudPostDetail))
	m.HandleFunc("GET /api/viral/cloud/budget", s.h(s.viralCloudBudgetGet))
	m.HandleFunc("PUT /api/viral/cloud/budget", s.h(s.viralCloudBudgetSave))

	// Topic Editor: personal viral skill distillation, toxic-editor decision cards & cover PK (#822, #861)
	m.HandleFunc("GET /api/topic-editors", s.h(s.topicEditorsList))
	m.HandleFunc("GET /api/topic-editors/local-pool", s.h(s.topicEditorLocalPool))
	m.HandleFunc("POST /api/topic-editors/samples/extract-transcript", s.h(s.topicEditorSampleExtractTranscript))
	m.HandleFunc("POST /api/topic-editors/auto-bootstrap", s.h(s.topicEditorAutoBootstrap))
	m.HandleFunc("POST /api/topic-editors", s.h(s.topicEditorsCreate))
	m.HandleFunc("GET /api/topic-editors/{id}", s.h(s.topicEditorsGet))
	m.HandleFunc("PATCH /api/topic-editors/{id}", s.h(s.topicEditorsPatch))
	m.HandleFunc("DELETE /api/topic-editors/{id}", s.h(s.topicEditorsDelete))
	m.HandleFunc("GET /api/topic-editors/{id}/samples", s.h(s.topicEditorSamplesList))
	m.HandleFunc("POST /api/topic-editors/{id}/samples", s.h(s.topicEditorSamplesAdd))
	m.HandleFunc("POST /api/topic-editors/{id}/samples/batch-import", s.h(s.topicEditorSamplesBatchImport))
	m.HandleFunc("POST /api/topic-editors/{id}/samples/ai-recommend", s.h(s.topicEditorSamplesAIRecommend))
	m.HandleFunc("PATCH /api/topic-editors/{id}/samples/{sid}", s.h(s.topicEditorSamplesPatch))
	m.HandleFunc("DELETE /api/topic-editors/{id}/samples/{sid}", s.h(s.topicEditorSamplesDelete))
	m.HandleFunc("POST /api/topic-editors/{id}/compile", s.h(s.topicEditorCompile))
	m.HandleFunc("POST /api/topic-editors/{id}/ai-tune", s.h(s.topicEditorAITune))
	m.HandleFunc("POST /api/topic-editors/{id}/rollback", s.h(s.topicEditorRollback))
	m.HandleFunc("POST /api/topic-editors/{id}/audition", s.h(s.topicEditorAudition))
	m.HandleFunc("POST /api/topic-editors/{id}/ai-benchmarks", s.h(s.topicEditorAIBenchmarks))
	m.HandleFunc("POST /api/topic-editors/{id}/decide", s.h(s.topicEditorDecide))
	m.HandleFunc("POST /api/topic-editors/{id}/fix-light", s.h(s.topicEditorFixLight))
	m.HandleFunc("POST /api/topic-editors/{id}/feedback", s.h(s.topicEditorFeedback))
	m.HandleFunc("GET /api/topic-editors/{id}/sessions", s.h(s.topicEditorSessionsList))
	m.HandleFunc("PATCH /api/topic-editors/{id}/sessions/{sid}", s.h(s.topicEditorSessionPatch))

	// Personal Daily Creative Briefing Engine (#929)
	m.HandleFunc("GET /api/briefing/latest", s.h(s.briefingLatest))
	m.HandleFunc("GET /api/briefing/list", s.h(s.briefingList))
	m.HandleFunc("GET /api/briefing/settings", s.h(s.briefingSettingsGet))
	m.HandleFunc("PUT /api/briefing/settings", s.h(s.briefingSettingsPut))
	m.HandleFunc("GET /api/briefing/{id}", s.h(s.briefingGet))
	m.HandleFunc("POST /api/briefing/generate", s.h(s.briefingGenerate))
	m.HandleFunc("POST /api/briefing/{id}/export-article", s.h(s.briefingExportArticle))
	m.HandleFunc("POST /api/briefing/feedback", s.h(s.briefingFeedback))

	// extensible prompt packs (local-only open-source & community prompt libraries) (#480)
	m.HandleFunc("GET /api/prompt-packs", s.h(s.promptPacksList))
	m.HandleFunc("GET /api/prompt-packs/market", s.h(s.promptPacksMarketList))
	m.HandleFunc("POST /api/prompt-packs/market/sources", s.h(s.promptPacksMarketAddSource))
	m.HandleFunc("DELETE /api/prompt-packs/market/sources/{id}", s.h(s.promptPacksMarketRemoveSource))
	m.HandleFunc("POST /api/prompt-packs/market/install", s.h(s.promptPacksInstall))
	m.HandleFunc("POST /api/prompt-packs/market/{id}/uninstall", s.h(s.promptPacksUninstall))
	m.HandleFunc("POST /api/prompt-packs/{id}/cache/clear", s.h(s.promptPacksClearCache))
	m.HandleFunc("GET /api/prompt-packs/items", s.h(s.promptPacksQueryItems))
	m.HandleFunc("GET /api/prompt-packs/{packId}/items/{itemId}", s.h(s.promptPacksGetItem))
	m.HandleFunc("GET /api/prompt-packs/{packId}/items/{itemId}/image", s.observeMedia("GET /api/prompt-packs/image", s.promptPacksItemImage))
	m.HandleFunc("POST /api/prompt-packs/{packId}/items/{itemId}/favorite", s.h(s.promptPacksToggleFavorite))
	m.HandleFunc("POST /api/prompt-packs/{packId}/items/{itemId}/translate", s.h(s.promptPacksTranslateItem))
	m.HandleFunc("POST /api/prompt-packs/{packId}/items/{itemId}/save-to-vault", s.h(s.promptPacksSaveToVault))
	m.HandleFunc("POST /api/settings/clip-token/rotate", s.h(s.clipTokenRotate))
	m.HandleFunc("POST /api/settings/clipper/prepare", s.h(s.clipperPrepare))
	m.HandleFunc("GET /api/extensions/versions", s.h(s.extensionsVersions))

	// multi-platform browser publisher extension ("手绘风多平台发布助手") + direct site API (#279)
	m.HandleFunc("POST /api/settings/publisher/prepare", s.h(s.publisherPrepare))
	m.HandleFunc("POST /api/settings/publish-token/rotate", s.h(s.publishTokenRotate))
	m.HandleFunc("GET /api/publisher/ping", s.h(s.publisherPing))
	m.HandleFunc("GET /api/publisher/status", s.h(s.publisherStatus))
	m.HandleFunc("GET /api/publisher/handraw-boards", s.h(s.publisherHandrawBoards))
	m.HandleFunc("POST /api/publisher/check-auth", s.h(s.publisherCheckAuth))
	m.HandleFunc("POST /api/publisher/weixin-keepalive", s.h(s.publisherWeixinKeepAlive))
	m.HandleFunc("POST /api/publisher/weixin/upload-images", s.h(s.publisherWeixinUploadImages))
	m.HandleFunc("POST /api/publisher/preflight", s.h(s.publisherPreflight))
	m.HandleFunc("POST /api/publisher/jobs", s.h(s.publisherCreateJob))
	m.HandleFunc("GET /api/publisher/jobs/{id}", s.h(s.publisherGetJob))
	m.HandleFunc("GET /api/publisher/jobs/{id}/media/{idx}", s.publisherJobMedia)
	m.HandleFunc("GET /api/publisher/history", s.h(s.publisherHistory))
	m.HandleFunc("GET /api/publisher/ws", s.publisherWS)

	// account + site
	m.HandleFunc("GET /api/deeplink/pending", s.h(s.pendingDeepLinkGet))
	m.HandleFunc("GET /api/account", s.h(s.account))
	m.HandleFunc("POST /api/account/login", s.h(s.loginStart))
	m.HandleFunc("GET /api/account/login", s.h(s.loginStatus))
	m.HandleFunc("POST /api/account/login/cancel", s.h(s.loginCancel))
	m.HandleFunc("POST /api/account/logout", s.h(s.logout))
	m.HandleFunc("GET /api/account/balance", s.h(s.balance))
	m.HandleFunc("POST /api/account/wallet", s.h(s.accountWallet))
	m.HandleFunc("POST /api/account/checkin", s.h(s.accountCheckin))
	m.HandleFunc("GET /api/account/level", s.h(s.accountLevel))
	m.HandleFunc("GET /api/site/collections", s.h(s.siteCollections))
	m.HandleFunc("POST /api/site/collections/toggle", s.h(s.siteCollectionsToggle))
	m.HandleFunc("POST /api/site/interactions/like", s.h(s.siteInteractionsLike))
	m.HandleFunc("GET /api/site/history", s.h(s.siteHistory))
	m.HandleFunc("DELETE /api/site/history", s.h(s.siteHistoryClear))
	m.HandleFunc("DELETE /api/site/history/{id}", s.h(s.siteHistoryDelete))
	m.HandleFunc("GET /api/site/discover", s.h(s.siteDiscover))
	m.HandleFunc("GET /api/site/windvane", s.h(s.siteWindvane))
	m.HandleFunc("GET /api/site/activities", s.h(s.siteActivities))
	m.HandleFunc("POST /api/site/activities/{id}/submit", s.h(s.siteActivitySubmit))
	m.HandleFunc("GET /api/site/group-qr", s.h(s.siteGroupQR))
	m.HandleFunc("GET /api/site/works/{id}", s.h(s.siteWorkDetail))
	m.HandleFunc("POST /api/site/works/{id}/unlock", s.h(s.siteWorkUnlock))
	m.HandleFunc("POST /api/site/works/{id}/comments", s.h(s.siteWorkCommentCreate))
	m.HandleFunc("GET /api/site/users/{username}/card", s.h(s.siteUserCard))
	m.HandleFunc("POST /api/site/users/{username}/follow", s.h(s.siteUserFollow))
	m.HandleFunc("GET /api/site/inspirations", s.h(s.siteInspirationsFeed))
	m.HandleFunc("GET /api/site/inspirations/hidden", s.h(s.siteInspirationsHiddenList))
	m.HandleFunc("GET /api/site/inspirations/{id}", s.h(s.siteInspirationDetail))
	m.HandleFunc("POST /api/site/inspirations/{id}/hide", s.h(s.siteInspirationHide))
	m.HandleFunc("POST /api/site/inspirations/{id}/unhide", s.h(s.siteInspirationUnhide))
	m.HandleFunc("POST /api/site/preferences/nsfw", s.h(s.sitePreferencesNsfw))
	m.HandleFunc("POST /api/site/inspirations/{id}/unlock", s.h(s.siteInspirationUnlock))
	m.HandleFunc("GET /api/site/inspirations/{id}/comments", s.h(s.siteInspirationCommentsList))
	m.HandleFunc("POST /api/site/inspirations/{id}/comments", s.h(s.siteInspirationCommentCreate))
	m.HandleFunc("GET /api/site/creator-earnings", s.h(s.siteCreatorEarnings))
	m.HandleFunc("POST /api/site/history/{id}/download", s.h(s.siteHistoryDownload))
	m.HandleFunc("POST /api/open", s.h(s.open))
	m.HandleFunc("POST /api/files/rename", s.h(s.renameLocalFile))

	// settings, providers, harnesses, plugins, updates
	m.HandleFunc("GET /api/auto-share", s.h(s.autoShareList))
	m.HandleFunc("GET /api/auto-share/scan-preview", s.h(s.autoShareScanPreview))
	m.HandleFunc("POST /api/auto-share/scan", s.h(s.autoShareScanNow))
	m.HandleFunc("POST /api/auto-share/skip-all", s.h(s.autoShareSkipAll))
	m.HandleFunc("POST /api/auto-share/{id}/skip", s.h(s.autoShareSkip))
	m.HandleFunc("POST /api/auto-share/{id}/now", s.h(s.autoSharePublishNow))
	m.HandleFunc("POST /api/auto-share/{id}/retry", s.h(s.autoShareRetry))
	m.HandleFunc("DELETE /api/auto-share/history", s.h(s.autoShareClearHistory))
	m.HandleFunc("DELETE /api/auto-share/{id}", s.h(s.autoShareDeleteItem))
	m.HandleFunc("POST /api/settings/storage/{action}", s.h(s.storageAction))
	m.HandleFunc("GET /api/settings", s.h(s.getSettings))
	m.HandleFunc("PATCH /api/settings", s.h(s.patchSettings))
	m.HandleFunc("POST /api/settings/works-dir/inspect", s.h(s.inspectWorksDir))
	m.HandleFunc("POST /api/settings/works-dir/switch", s.h(s.switchWorksDir))
	m.HandleFunc("GET /api/harnesses", s.h(s.harnessesList))
	m.HandleFunc("POST /api/harnesses/rescan", s.h(s.harnessesRescan))
	m.HandleFunc("POST /api/harnesses/session/reset", s.h(s.harnessResetSession))
	m.HandleFunc("GET /api/harnesses/{id}/models", s.h(s.harnessModels))
	m.HandleFunc("PUT /api/harnesses/{id}", s.h(s.harnessPut))
	m.HandleFunc("DELETE /api/harnesses/{id}", s.h(s.harnessDelete))
	m.HandleFunc("POST /api/harnesses/{id}/test", s.h(s.harnessTest))
	m.HandleFunc("POST /api/providers", s.h(s.providerPut))
	m.HandleFunc("DELETE /api/providers/{id}", s.h(s.providerDelete))
	m.HandleFunc("POST /api/providers/{id}/models", s.h(s.providerModels))
	m.HandleFunc("POST /api/providers/{id}/test", s.h(s.providerTest))
	m.HandleFunc("GET /api/plugins", s.h(s.pluginList))
	m.HandleFunc("GET /api/plugins/updates", s.h(s.pluginUpdatesSummary))
	m.HandleFunc("POST /api/plugins/check", s.h(s.pluginCheckUpdates))
	m.HandleFunc("POST /api/plugins/update", s.h(s.pluginUpdateAll))
	m.HandleFunc("POST /api/plugins/{id}/update", s.h(s.pluginUpdateOne))
	m.HandleFunc("GET /api/plugins/dsh/discover", s.h(s.pluginDSHDiscover))
	m.HandleFunc("GET /api/plugins/dsh/status", s.h(s.pluginDSHStatus))
	m.HandleFunc("GET /api/plugins/market", s.h(s.pluginMarketList))
	m.HandleFunc("POST /api/plugins/market/sources", s.h(s.pluginMarketAddSource))
	m.HandleFunc("DELETE /api/plugins/market/sources/{id}", s.h(s.pluginMarketRemoveSource))
	m.HandleFunc("POST /api/plugins/market/install", s.h(s.pluginMarketInstall))
	m.HandleFunc("GET /api/plugins/market/installs", s.h(s.pluginMarketInstalls))
	m.HandleFunc("POST /api/plugins/market/install/cancel", s.h(s.pluginMarketInstallCancel))
	m.HandleFunc("PATCH /api/plugins/{id}", s.h(s.pluginPatch))
	m.HandleFunc("POST /api/plugins/install", s.h(s.pluginInstall))
	m.HandleFunc("DELETE /api/plugins/{id}", s.h(s.pluginRemove))
	m.HandleFunc("POST /api/plugins/{id}/call", s.h(s.pluginCall))
	m.HandleFunc("POST /api/extensions/submissions/inspect", s.h(s.extensionSubmissionInspect))
	m.HandleFunc("POST /api/extensions/submissions", s.h(s.extensionSubmissionCreate))
	m.HandleFunc("GET /api/extensions/submissions/mine", s.h(s.extensionSubmissionMine))
	m.HandleFunc("GET /api/update", s.h(s.updateStatus))
	m.HandleFunc("POST /api/update/check", s.h(s.updateCheck))
	m.HandleFunc("POST /api/update/download", s.h(s.updateDownload))
	m.HandleFunc("POST /api/update/apply", s.h(s.updateApply))
	m.HandleFunc("POST /api/update/resources", s.h(s.updateResources))
	m.HandleFunc("GET /api/logs", s.h(s.logsGet))
	m.HandleFunc("POST /api/logs/clear", s.h(s.logsClear))
	m.HandleFunc("POST /api/logs/open-dir", s.h(s.logsOpenDir))
	m.HandleFunc("GET /api/telemetry/inspect", s.h(s.telemetryInspect))
	m.HandleFunc("POST /api/telemetry/event", s.h(s.telemetryEvent))
	m.HandleFunc("POST /api/app/quit", s.h(s.appQuit))
	m.HandleFunc("POST /api/quick/hide", s.h(func(w http.ResponseWriter, r *http.Request) (any, error) { s.Host.HideQuick(); return okv, nil }))
	m.HandleFunc("POST /api/window/main", s.h(func(w http.ResponseWriter, r *http.Request) (any, error) { s.Host.ShowMain(); return okv, nil }))

	// UI
	m.HandleFunc("/", s.ui)
}

const maxStaticETagEntries = 2048

type staticETagKey struct {
	fsys fs.FS
	path string
}

var (
	staticETagMu    sync.RWMutex
	staticETagCache = map[staticETagKey]string{}
)

func isStaticUIAsset(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".js", ".css", ".html", ".svg", ".woff2", ".png", ".webp":
		return true
	default:
		return false
	}
}

func (s *Server) staticAssetETag(p string, info fs.FileInfo) string {
	if info == nil || info.IsDir() || !info.ModTime().IsZero() {
		return ""
	}
	t := reflect.TypeOf(s.Web)
	cacheable := t != nil && t.Comparable()
	var key staticETagKey
	if cacheable {
		key = staticETagKey{fsys: s.Web, path: p}
		staticETagMu.RLock()
		tag, ok := staticETagCache[key]
		staticETagMu.RUnlock()
		if ok {
			return tag
		}
	}
	data, err := fs.ReadFile(s.Web, p)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	if cacheable {
		staticETagMu.Lock()
		if len(staticETagCache) < maxStaticETagEntries {
			staticETagCache[key] = tag
		}
		staticETagMu.Unlock()
	}
	return tag
}

func (s *Server) ui(w http.ResponseWriter, r *http.Request) {
	if s.Web == nil {
		http.NotFound(w, r)
		return
	}
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if p == "" || p == "." {
		p = "index.html"
	}
	info, err := fs.Stat(s.Web, p)
	if err != nil {
		p = "index.html"
		info, _ = fs.Stat(s.Web, p)
	}
	if p == "index.html" || p == "quick.html" || p == "dsh-host.html" {
		// The page needs the API token; a cookie scoped to this origin carries it.
		http.SetCookie(w, &http.Cookie{Name: "hw", Value: s.Token, Path: "/", HttpOnly: false, SameSite: http.SameSiteStrictMode})
		w.Header().Set("Cache-Control", "no-store")
	} else if isStaticUIAsset(p) {
		if etag := s.staticAssetETag(p, info); etag != "" {
			// Embedded UI assets have zero ModTime in embed.FS; revalidate with ETag
			// so upgrades always fetch fresh assets (#255) while avoiding redundant
			// loopback body transfers during normal navigation/reloads (#959).
			w.Header().Set("ETag", etag)
			w.Header().Set("Cache-Control", "no-cache")
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && etagMatches(r.Header.Get("If-None-Match"), etag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		} else {
			// Non-embedded/dev assets (non-zero ModTime) or unreadable entries stay no-store.
			w.Header().Set("Cache-Control", "no-store")
		}
	}
	http.ServeFileFS(w, r, s.Web, p)
}

func (s *Server) boot(w http.ResponseWriter, r *http.Request) (any, error) {
	p, _ := s.pack()
	st := settings.Get()
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	siteBase := strings.TrimRight(st.SiteBase, "/")
	if s.Site != nil && s.Site.Base() != "" {
		siteBase = strings.TrimRight(s.Site.Base(), "/")
	}
	hasImgProv := false
	hasTxtProv := false
	for _, prov := range st.Providers {
		if !prov.Enabled {
			continue
		}
		if len(prov.ImageModels()) > 0 {
			hasImgProv = true
		}
		if len(prov.TextModels()) > 0 {
			hasTxtProv = true
		}
	}
	hasReadyHarness := false
	for _, hs := range harnesses.Discover(st.Harnesses) {
		if hs.Available {
			hasReadyHarness = true
			break
		}
	}
	out := map[string]any{
		"version":                  s.Version,
		"token":                    s.Token,
		"stats":                    s.DB.Stats(),
		"dataDir":                  dataRoot(),
		"loggedIn":                 loggedIn,
		"siteBase":                 siteBase,
		"authOnboarded":            st.AuthOnboarded,
		"hasImageProvider":         hasImgProv,
		"hasTextProviderOrHarness": hasTxtProv || hasReadyHarness,
		"defaultModel":             st.DefaultModel,
		"defaultTextModel":         st.DefaultTextModel,
		"defaultVisionModel":       st.DefaultVisionModel,
		"sceneModels":              st.SceneModels,
	}
	if p != nil {
		out["pack"] = map[string]any{"version": p.Version, "styles": len(p.Styles), "layouts": len(p.Layouts), "colors": len(p.Colors), "tones": len(p.Tones)}
	}
	out["plugins"] = s.Plugins.States()
	return out, nil
}

// customResources returns the user's own styles and layouts as resources.
func (s *Server) customResources() ([]resources.Style, []resources.Layout) {
	var styles []resources.Style
	var layouts []resources.Layout
	if s.DB == nil {
		return nil, nil
	}
	if docs, err := s.DB.ListDocs("style", false); err == nil {
		for _, d := range docs {
			var st resources.Style
			if json.Unmarshal(d.Data, &st) == nil && st.Number != "" {
				st.Source = "mine"
				styles = append(styles, st)
			}
		}
	}
	if docs, err := s.DB.ListDocs("layout", false); err == nil {
		for _, d := range docs {
			var l resources.Layout
			if json.Unmarshal(d.Data, &l) == nil && l.ID != "" {
				l.Source = "mine"
				layouts = append(layouts, l)
			}
		}
	}
	return styles, layouts
}

var _ = store.Now
