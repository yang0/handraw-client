# 发布客户端

对应 #43。推送 `v*` 标签后，`.github/workflows/release.yml` 会构建 Windows（amd64、arm64）和 macOS（arm64、amd64）安装包，生成 `SHA256SUMS` 和 ed25519 签名 `SHA256SUMS.sig`，发布到 GitHub Releases。客户端的自动更新只接受签名校验通过的版本。

## 第一次：准备签名密钥（只做一次）

```sh
go run -tags nogui ./tools/signsums keygen
```

会输出两行：

- **公钥**：放到仓库 Settings → Secrets and variables → Actions → **Variables**，名称 `HANDRAW_RELEASE_PUBKEY`。公钥会在构建时写进客户端。
- **私钥种子**：放到同一页的 **Secrets**，名称 `HANDRAW_RELEASE_SIGNING_KEY`。另外离线保存一份（例如密码管理器）。私钥丢失后只能换新密钥，已安装的旧版本将无法自动更新到用新密钥签名的版本。

两项缺任何一项，流水线会在构建前停止，不会发布未签名的版本。

## 每次发版

```sh
git tag -a v0.5.0 -m "手绘风 v0.5.0：……更新说明……"
git push origin v0.5.0
```

标签说明会作为 Release 的说明。构建完成后在 Releases 页面检查 8 个文件：Windows 4 个（`handraw-windows-{amd64,arm64}.zip` 供浏览器下载以降低 Safe Browsing 误报 + `handraw-windows-{amd64,arm64}.exe` 供客户端自更新）、macOS 2 个、`SHA256SUMS`、`SHA256SUMS.sig`。

Windows 构建会通过 `go-winres` 动态写入与标签一致的 `VERSIONINFO` 版本号，并保留 Go 符号表（不使用 `-s -w`），以降低杀毒软件与 Chrome Safe Browsing 静态误报率（#261）。

签名内容是 `handraw release <版本号>` 加 `SHA256SUMS`，一个签名只对一个版本有效，旧版本的签名不能冒充新版本。

## 只先发 Windows

某个平台还没验证完时，可以先发布 Windows，macOS 之后补上：

```sh
gh variable set HANDRAW_RELEASE_PLATFORMS --body windows   # 本次只发 Windows
git tag -a v0.6.0 -m "……"
git push origin v0.6.0
gh variable delete HANDRAW_RELEASE_PLATFORMS              # 流水线启动后恢复默认
```

也可以在 Actions 页面手动运行 Release，`platforms` 选 `windows`。

macOS 验证完成后，手动运行 Release，`tag` 填同一个版本、`platforms` 选 `all`：会把 macOS 安装包补进同一个 Release，并重新生成签名后的 `SHA256SUMS`。

客户端只在 Release 里有本平台安装包和签名文件时才提示更新（v0.6.0 起）。v0.5.0 及更早的 macOS 客户端会先看到新版本，点更新时提示“新版本没有 handraw-darwin-… 安装包”，补齐 macOS 安装包后即可正常更新。

## 备用更新源自动同步（Gitee & 官网镜像）

客户端默认按顺序尝试 3 个更新源：Gitee Releases（默认主源）→ `https://handraw-style.com/static/client/latest.json`（官网镜像）→ GitHub Releases。

- **官网镜像 & Gitee Releases 安装包自动同步（已全部自动生效）**：
  - 国内生产服务器上的 `handraw-sync-client.timer` 每 **5 分钟**自动检测 GitHub 最新签名版本，校验 SHA256 后原子发布到 `https://handraw-style.com/static/client/latest.json`，并同时通过国内高速链路把全部签名安装包与 `SHA256SUMS` / `SHA256SUMS.sig` 自动同步到 `yang02010/handraw-client` 的 Gitee Releases（避免 GitHub Actions 美国节点跨境直传 Gitee 被限速）。
- **Gitee 代码仓库自动同步（与 `handraw-style` 一致，已配置 `GITEE_RSA_PRIVATE_KEY`）**：
  - 每次推送到 GitHub `main` 分支或 `v*` 标签，`.github/workflows/mirror-gitee.yml` 会通过 SSH 自动同步代码与标签到 `yang02010/handraw-client`。

## 已知限制

- macOS 包默认执行整包 ad-hoc 签名并通过 `codesign --verify --deep --strict` 校验，但在未配置 Apple Developer ID 证书与公证前，macOS 15+ / 26 对浏览器下载的包仍会触发 Gatekeeper 拦截：请在「系统设置 → 隐私与安全性」点击「仍要打开」，或在终端执行 `xattr -dr com.apple.quarantine /Applications/手绘风.app`。配置官方零弹窗公证见 [docs/macos-signing.md](macos-signing.md)。
- Windows 包未配置代码签名证书时，SmartScreen 可能提示“未知发布者”，配置见 [docs/windows-signing.md](windows-signing.md)。
