# playlist2osu

导入网易云音乐公开歌单，为每首歌查找对应的 osu! 谱面链接。

- 管理多个歌单，增量更新并跨歌单复用匹配结果
- 查看最佳匹配、其他候选、封面和星级范围
- 支持 standard、taiko、catch 和 mania，可按模式、状态和星级筛选
- 按歌名、歌手、难度或游玩次数排序
- 后台匹配，支持暂停、继续和单曲重查
- 标记已下载的歌曲，按下载状态筛选

## 下载

| v0.2.0 | x64 | ARM64 |
|---|---|---|
| Windows | [下载 .exe](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-windows-amd64.exe) | [下载 .exe](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-windows-arm64.exe) |
| Linux | [下载 x64](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-linux-amd64) | [下载 ARM64](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-linux-arm64) |
| macOS | [下载 Intel 版](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-macos-amd64) | [下载 Apple 芯片版](https://github.com/WXY-V1hZ/playlist2osu/releases/download/v0.2.0/playlist2osu-v0.2.0-macos-arm64) |

将程序放在可写目录中运行，浏览器会自动打开。首次使用时，点击「配置 API」并按提示填写 osu! 应用凭据。

## 数据存储

程序仅在可执行文件同级的 `data/` 目录读写应用数据，包括配置、歌单、匹配缓存、歌手别名、下载标记和浏览偏好。所有文件均为 JSON，退出程序后即可自行查看、备份或删除。在设置中清除匹配缓存会保留已学习的歌手别名（`aliases.json`）和下载标记。浏览器和操作系统自行管理历史记录和临时文件。

**`data/settings.json` 含明文 API 密钥，请勿分享。**

## 本地构建

需要 Go 1.24 或更高版本，无第三方依赖。

```sh
go build -o playlist2osu .
```

运行 `./build.sh` 可将上表六个版本构建到 `dist/`。

## 致谢

感谢 [OPP](https://github.com/osuplusplus/OPP) 的作者和贡献者。playlist2osu 的歌单导入、谱面匹配和难度筛选参考了该项目的实现。
