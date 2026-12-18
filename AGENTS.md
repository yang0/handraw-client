# Notes for contributors and coding agents

## Issue-first development

Before changing product code, tests, configuration, or docs for a development task:

1. Create or identify a GitHub Issue in https://github.com/yang0/handraw-client describing the request or bug, intended behavior, and acceptance criteria. Split broad work into focused Issues and cross-link them.
2. Only after the Issue exists, implement the change.
3. Reference the Issue number in commit messages (`feat: ... (#12)`). Update the Issue with commits, tests actually run, and any manual verification still outstanding.
4. Do not close an Issue based only on a commit or a source-text assertion. Verify the real interaction and layout on Windows and macOS where applicable, and say what could not be verified.
5. Changes that need handraw-web or handraw-style get their own Issue in that repository, linked both ways.

## Security

- This repository is public. Never commit credentials, server passwords, API keys, user data, or private website code.
- `需求.md` and `.local/` are ignored for that reason.

## Design reference

- Product: `docs/product.md`. Architecture follows Magpie (Go + Wails v3 + system WebView + plugin runtime); see section 5.
- Visual: warm paper, ink typography, vermilion actions; images are the focus. Honor reduced motion.
- **Multi-character casting invariant (all workflows)**: Regardless of workflow type (`custom_graph`, `xhs_batch`, `novel_promo`, or future workflows), whenever a workflow involves multiple persistent characters, **every character must have its own dedicated character-casting node** (or dedicated `novel_bible.characters` entry in `novel_promo`) with its own independent 16:9 three-view or four-view turnaround sheet. Never combine multiple characters into a single casting node or casting sheet.
- **Self-contained per-image topic invariant (all workflows)**: Every image generation call is stateless and has zero memory of previous/next pages. Every generated per-page `topic`/`theme`/`prompt` must be fully self-contained (40–90 Chinese characters): name exact characters + brief visual identity/outfit (no bare pronouns like `她/他/两人/主角/对方/同上`), state concrete time & location, describe visible observable actions/expressions instead of abstract plot summaries (e.g., avoid `她终于回应，两人约定明天继续加班`), and include key story objects.
- **No cover page for comics/story series**: For comics, manga, storybooks, `role_series`, and `novel_promo` (`comic_storyboard` / `hybrid_promo`), do NOT generate a cover/title-poster page on Page 1; start directly on Scene 1 of the story with concrete action and story layouts (`SB-006`, `SC-025`, `SB-003`, `SB-007`, `SC-005`, `SB-002`, etc.) instead of `SC-001` or `IG-*`.
