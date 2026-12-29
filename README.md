# playlist2osu · osu! 歌单找谱

导入网易云音乐公开歌单，按歌名、歌手和时长匹配 osu! 谱面。可以按模式、状态和星级筛选，查看其他候选，并标记已下载的歌曲。歌单更新后，只需补查新增歌曲和未搜索过的模式。

**[下载最新版本](https://github.com/WXY-V1hZ/playlist2osu/releases/latest)** · 在 Assets 中选择对应系统和架构的文件。大多数 Windows 电脑选 `windows-amd64.exe`，Apple 芯片的 Mac 选 `macos-arm64`，Intel Mac 选 `macos-amd64`。Linux 和 macOS 下载后可用 `chmod +x 文件名` 添加执行权限。

把对应系统的可执行文件放到可写的独立目录，运行后自动打开本机浏览器。无需安装 Go、Node.js 或数据库。请只分发可执行文件。Windows 和 macOS 版未做发布者签名或公证。

## 首次使用

1. 点击「配置 API」，在 [osu! 账户设置](https://osu.ppy.sh/home/account/edit) 中创建 OAuth 应用，回调地址留空。每个人使用自己的凭据。
2. 填写 Client ID 和 Client Secret，点击「验证并保存」。授权令牌只保留在内存中。
3. 输入网易云公开歌单 ID 或包含 ID 的链接。默认查全部模式，也能指定多个模式分别查询。
4. 「增量更新」同步歌单并复用已有缓存。未找到的歌曲也会缓存。点击歌曲旁的 ↻ 重查一首，或打开模式菜单全量重查。全量重查会更新共享的对应模式结果。
5. 「歌单」可以切换或删除本地歌单。删除列表仍保留共享缓存和下载标记。关闭标签页不会停止匹配；没有任务且页面停止连接约两分钟后服务退出。暂停中的任务仍占用服务，需要重新打开程序继续或停止。点击「退出」可立即结束。请退出后再移动目录或更新程序。

只监听本机回环地址。浏览器没自动打开时，可用终端显示的地址访问。日常运行请使用同一目录中的同一份程序。匹配依赖网络和第三方接口，未找到不代表没有谱面，较弱的同名匹配需要人工核对。

## 便携数据

应用把数据放到可执行文件同级的 data 目录。浏览器和操作系统仍可能在各自目录中保存历史、临时文件等。请退出后再备份或编辑 JSON 文件。

| 路径 | 用途 |
|---|---|
| data/settings.json | 明文应用凭据，绝不要分享 |
| data/downloaded.json | 已下载歌曲的网易云 ID 数组 |
| data/playlists/ | 按歌单 ID 保存曲目和搜索范围 |
| data/cache/ | 按歌曲 ID 保存匹配结果和已搜索模式 |
| data/views/ | 各歌单的分类、关键词、筛选、排序和页码 |
| data/current.json、data/port.json | 最近打开的歌单和本地端口 |

更换电脑时复制整个 data 目录，并使用新系统对应的程序。在同一目录替换程序即可升级。切勿把带有 data 的目录公开发布。

在终端运行 `./playlist2osu --check` 可验证已保存的凭据并执行一次官方搜索。

## 本地构建

Go 1.24 或更高版本，标准库，无第三方模块。前端内嵌，修改 index.html 之后需要重新构建。

```sh
go test -buildvcs=false ./...
go build -buildvcs=false -trimpath -ldflags="-s -w" -o playlist2osu .
./build.sh
```

最后一个脚本交叉构建 dist 下的 Linux、Windows、macOS 的 amd64 和 arm64 版本。请使用编译好的文件运行，go run 会使用临时可执行目录。

## 致谢

playlist2osu 的灵感来自 [OPP](https://github.com/osuplusplus/OPP) 的歌单导入功能。开发过程中，我们参考了 OPP 搜索谱面、比较候选结果和按难度筛选的做法。感谢 OPP 的作者和贡献者公开分享这些实现。
