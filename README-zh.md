# Glow

在命令行里渲染 Markdown，华丽登场！

<p align="center">
    <img src="https://stuff.charm.sh/glow/glow-banner-github.gif" alt="Glow Logo">
    <a href="https://github.com/charmbracelet/glow/releases"><img src="https://img.shields.io/github/release/charmbracelet/glow.svg" alt="Latest Release"></a>
    <a href="https://pkg.go.dev/github.com/charmbracelet/glow?tab=doc"><img src="https://godoc.org/github.com/golang/gddo?status.svg" alt="GoDoc"></a>
    <a href="https://github.com/charmbracelet/glow/actions"><img src="https://github.com/charmbracelet/glow/workflows/build/badge.svg" alt="Build Status"></a>
    <a href="https://goreportcard.com/report/github.com/charmbracelet/glow"><img src="https://goreportcard.com/badge/charmbracelet/glow" alt="Go ReportCard"></a>
</p>

<p align="center">
    <img src="https://github.com/user-attachments/assets/c2246366-f84b-4847-b431-32a61ca07b74" width="800" alt="Glow UI Demo">
</p>

## 这是什么？

Glow 是一个基于终端的 Markdown 阅读器，从零设计，只为展现命令行的
美感与力量。

用它来发现 Markdown 文件、直接在命令行里阅读文档。Glow 会在子目录或
本地 Git 仓库中查找本地 Markdown 文件。

## 安装

### 包管理器

```bash
# macOS 或 Linux
brew install glow
```

```bash
# macOS（使用 MacPorts）
sudo port install glow
```

```bash
# Arch Linux（btw）
pacman -S glow
```

```bash
# Void Linux
xbps-install -S glow
```

```bash
# Nix shell
nix-shell -p glow --command glow
```

```bash
# FreeBSD
pkg install glow
```

```bash
# Solus
eopkg install glow
```

```bash
# Windows（使用 Chocolatey、Scoop 或 Winget）
choco install glow
scoop install glow
winget install charmbracelet.glow
```

```bash
# Android（使用 termux）
pkg install glow
```

```bash
# Ubuntu（Snapcraft）
sudo snap install glow
```

```bash
# Debian/Ubuntu
sudo mkdir -p /etc/apt/keyrings
curl -fsSL https://repo.charm.sh/apt/gpg.key | sudo gpg --dearmor -o /etc/apt/keyrings/charm.gpg
echo "deb [signed-by=/etc/apt/keyrings/charm.gpg] https://repo.charm.sh/apt/ * *" | sudo tee /etc/apt/sources.list.d/charm.list
sudo apt update && sudo apt install glow
```

```bash
# Fedora/RHEL
echo '[charm]
name=Charm
baseurl=https://repo.charm.sh/yum/
enabled=1
gpgcheck=1
gpgkey=https://repo.charm.sh/yum/gpg.key' | sudo tee /etc/yum.repos.d/charm.repo
sudo yum install glow
```

也可以从 [releases][releases] 页面下载二进制文件。提供 macOS、Linux、
Windows、FreeBSD 和 OpenBSD 的二进制文件，以及 Debian、RPM 和 Alpine
软件包。macOS、Linux、FreeBSD 和 OpenBSD 还提供 ARM 构建。

### Go

或者直接用 `go` 安装：

```bash
go install charm.land/glow/v3@latest
```

### 从源码构建（需要 Go 1.27.5+）

```bash
git clone https://github.com/charmbracelet/glow.git
cd glow
go build
```

[releases]: https://github.com/charmbracelet/glow/releases

## TUI 界面

不带任何参数直接运行 `glow` 即可启动文本用户界面，浏览本地文件。
Glow 会查找当前目录及其子目录中的 Markdown 文件；如果你位于 Git
仓库中，Glow 会搜索整个仓库。

Markdown 文件可以用 Glow 的高性能分页器阅读。你熟悉的大部分 `less`
按键都通用，也可以按 `?` 列出快捷键。

## 命令行

除了 TUI，Glow 还提供处理 Markdown 的命令行。将 Markdown 来源作为
主参数即可格式化文档：

```bash
# 从文件读取
glow README.md

# 从标准输入读取
echo "[Glow](https://github.com/charmbracelet/glow)" | glow -

# 从 GitHub / GitLab 获取 README
glow github.com/charmbracelet/glow

# 从 HTTP 获取 Markdown
glow https://host.tld/file.md
```

### 自动换行

`-w` 标志可以设置输出换行的最大宽度：

```bash
glow -w 60
```

### 分页

命令行输出可以用 `-p` 标志在你偏好的分页器中显示。如果没有显式设置
`$PAGER`，默认使用支持 ANSI 的 `less -r`。

### 图片

如果你的终端支持 kitty 图形协议（如 kitty、Ghostty、WezTerm）或
sixel，文档中的图片会直接在终端里渲染：

```bash
glow README.md
```

支持情况会自动检测，命令行和 TUI 分页器中都适用，图片会随文本滚动。
可以用 `--images=false` 标志关闭图片，或用 `GLOW_IMAGE_PROTOCOL`
环境变量强制指定（`auto`、`kitty`、`sixel` 或 `none`）。

大图片会在传输前自动缩小到终端实际能显示的尺寸，因此即使是很大的
照片也能快速渲染。还可以用 `--image-max-rows`（默认 20 个终端行，
0 表示不限制）或 `imageMaxRows` 配置项限制其大小。

默认不加载以 `http(s)` URL 引用的图片：获取它们会把你的 IP 地址
暴露给图片所在的主机，就像跟踪像素一样。取而代之，URL 会被渲染为
链接，后面附注说明图片未加载。在配置中设置 `loadRemoteImages: true`
（或 `GLOW_LOAD_REMOTE_IMAGES=true`）即可获取并渲染它们。在 TUI 中，
文档文本会立即显示，状态栏的转轮会在远程图片获取期间转动。

### 样式

可以用 `-s` 标志选择样式。不提供标志时，`glow` 会尝试检测终端
当前的背景颜色，自动为你选择 `dark` 或 `light` 样式。

```bash
glow -s [dark|light]
```

也可以提供自定义的 JSON 样式表：

```bash
glow -s mystyle.json
```

更多用法细节请查看：

```bash
glow --help
```

查看 [Glamour 样式区](https://github.com/charmbracelet/glamour/blob/main/styles/gallery/README.md)
寻找更多样式，或者[自己动手做一个](https://github.com/charmbracelet/glamour/tree/main/styles)！

## 配置文件

如果你发现自己总在给 `glow` 传相同的标志，创建配置文件大概是个好
主意。运行 `glow config`，它会在你喜欢的 $EDITOR 中打开。或者手动
将名为 `glow.yml` 的文件放在你平台的默认配置路径下。如果不确定路径
在哪，请参考 `glow --help`。

下面是一个配置示例：

```yaml
# 样式名或 JSON 路径（默认 "auto"）
style: "light"
# 鼠标滚轮支持（仅 TUI 模式）
mouse: true
# 使用分页器显示 Markdown
pager: true
# 在第几列换行？
width: 80
# 显示所有文件，包括隐藏和被忽略的
all: false
# 显示行号（仅 TUI 模式）
showLineNumbers: false
# 保留输出中的换行
preserveNewLines: false
# 终端支持时渲染图片（kitty 或 sixel 图形）
images: true
# 图片最多占用的终端行数（0 表示不限制）
imageMaxRows: 20
# 加载以 http(s) URL 引用的图片，默认关闭以免泄露你的 IP
loadRemoteImages: false
```

## 参与贡献

见[贡献指南][contribute]。

[contribute]: https://github.com/charmbracelet/glow/contribute

## 反馈

我们很想听听你对这个项目的想法。欢迎给我们留言！

- [Twitter](https://twitter.com/charmcli)
- [The Fediverse](https://mastodon.social/@charmcli)
- [Discord](https://charm.sh/chat)

## 许可证

[MIT](https://github.com/charmbracelet/glow/raw/main/LICENSE)

---

[Charm](https://charm.sh) 的一部分。

<a href="https://charm.sh/"><img alt="The Charm logo" src="https://stuff.charm.sh/charm-badge.jpg" width="400"></a>

Charm热爱开源 • Charm loves open source
