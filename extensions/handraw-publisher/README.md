# 手绘风多平台发布助手（Chrome / Edge 扩展）

配合手绘风客户端（`handraw-client`），将本地文章与套图一键存入以下平台**草稿箱**（免 API Key、复用本机浏览器登录态、绝不自动群发）：

- **微信公众号**（`mp.weixin.qq.com`）：后台上传全部配图至微信素材库并直接写入公众号草稿箱。
- **小红书**（`creator.xiaohongshu.com`）：打开创作中心自动上传多图、填写标题与正文并点击「暂存离开」存入草稿箱。
- **X (Twitter)**（`x.com`）：支持 X Articles 长文草稿箱（GraphQL 自动上传封面与插图）以及 X 图文推文草稿（≤4 张图）。

> 手绘风网站（`handraw-style.com`）发布由客户端直接通过官方 API 完成，无需依赖本插件。

## 安装方式（免手动配对）

1. 在手绘风客户端 **设置 → 浏览器插件 → 手绘风多平台发布助手** 点击「准备并打开插件目录」（会自动写入预配对 `defaults.json`）。
2. 在 Chrome / Edge 打开 `chrome://extensions`（或 `edge://extensions`），开启右上角 **开发者模式**。
3. 点击 **加载已解压的扩展程序**，选择刚打开的 `handraw-publisher` 文件夹即可自动连上本机客户端。
