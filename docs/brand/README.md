# FractalMind 视觉识别 · 分形树

![分形树与 FractalMind 字标](open-branch/cover-zh.png)

树干向两侧分叉，更小的分叉在枝头重复出现。六个枝端保留平切面，内转角略微收圆，中央留白。海报树冠沿用同一个分叉结构。

## 下载 VI 资料

- [完整 VI 压缩包](FractalMind-Open-Branch-Together.zip)
- [六页视觉规范 PDF](FractalMind-VI.pdf)
- [矢量标志、头像与中英文分享封面](open-branch/)
- [多尺寸 PNG 和应用图标](png/)
- [Adobe 色板与色值表](colors/)
- [官网桌面与移动端实景](screens/)

## 标志

| 场景 | 浅色底 | 深色底 |
| --- | --- | --- |
| 横向组合，建议宽度至少 128 px | [朱橙与松墨](open-branch/lockup.svg) | [纸白反白](open-branch/lockup-light.svg) |
| 独立标志，宽度至少 24 px | [朱橙](open-branch/mark.svg) · [松墨单色](open-branch/mark-ink.svg) | [纸白](open-branch/mark-light.svg) |
| App 图标 | [纸白底](open-branch/app-icon.svg) | [松墨底](open-branch/app-dark.svg) |

- 固定写作 **FractalMind**。产品全称为 **FractalMind OS**。中文和英文界面使用同一套字标。横向组合已转为矢量轮廓，使用时无需安装字体。
- 英文主标题写作 **Build ASI Together.**，在 ASI 后换行。中文主标题写作 **超级智能，生于协作。**，在逗号后换行。逗号与正文同色，句号用朱橙。
- 以树形的实际宽度为 W，独立标志和横向组合四周各留至少 W/4。保持原比例和字距，避免描边、阴影、旋转或变形。Logo 作为唯一链接内容时提供品牌名称，已有同名文字时将图标标为装饰。
- 16–23 px 使用[小尺寸图形](open-branch/favicon.svg)。微型标志加粗树干、加宽中心开口。头像使用[朱橙方底](open-branch/avatar.svg)，为平台圆形裁切留出边距。[GitHub 头像 PNG](open-branch/avatar-512.png) 为 512 × 512 像素。

## 配色

| 元素 | 浅色界面 | 深色 App |
| --- | --- | --- |
| 背景与正文 | 纸白 `#FAF7ED` 配松墨 `#1C211F` | 松墨 `#1C211F` 配纸白 `#FAF7ED` |
| 品牌图形 | 朱橙 `#F34724` | 纸白标志、朱橙树冠 |
| 主要操作 | 深朱橙 `#BC3316` 配白字 | 鼠尾草绿 `#BFD2BD` 配松墨字 |
| 次要文字 | `#585F58` | `#B9C2BB` |

纸白和松墨的对比度为 15.23∶1。白字与深朱橙的对比度为 5.80∶1，适合小字号按钮。鲜朱橙配白字仅为 3.66∶1，留给大图和标志。官网首屏固定纸白底，深色文档链接用浅橙。保留成功、警告和错误的独立状态色，搭配图标与文字。

[Adobe 色板](colors/02.ase) · [sRGB 色值和对比度](colors/02.csv)

## 字体和构图

- 英文展示标题使用 Source Serif 4，界面使用 Inter。中文标题和正文使用系统黑体或 Noto Sans SC。以字重和字号区分层级。正文建议 16 px、行高 26 px。编号和命令行使用 IBM Plex Mono 或系统等宽字体。
- [透明树冠](open-branch/canopy.svg)由选定海报的分形树提取，作为独立辅助图形使用。宽屏允许树冠从右侧出血，手机和 App 欢迎页可调整树冠角度，让枝端自然进入画面。标题、操作区和完整标志需要留在清晰的底色上。
- 分享封面使用 1200 × 630 像素的 [中文 PNG](open-branch/cover-zh.png) 和 [英文 PNG](open-branch/cover-en.png)。阅读、表格和主要工作区用素色背景。
- 官网首屏的光点沿树干分流至枝端。通过「探索 3D 模型」或 L0–L3+ 层级按钮进入可旋转的模型，选择「分形树」返回。导航栏可暂停页面动效，浏览器会记住选择。开启系统「减少动态效果」时，首屏展示静态分形树。

## 仓库维护

以 `open-branch/` 为准。修改主文件后，从仓库根目录执行 `node docs/brand/sync.mjs`，同步到官网和 Explorer。运行 `node docs/brand/sync.mjs --check` 可只检查差异。
