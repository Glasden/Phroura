# ADR-0004 视觉体系：浮岛布局加 agent 动态抽屉；三层 token；内嵌 Inter 和 JetBrains Mono；界面做中英双语

- 状态：已采纳（S5 于 2026-11-01 在 Windows 真机上验证通过，见 `spikes/05-webview-overlay/README.md`）
- 日期：2026-11-01

## 背景

S1 跑通以后，写第一块正式界面之前要定视觉方向（PROGRESS 的"视觉定稿"一条）。用户提了四个要求：

1. 整体向 Claude Desktop 靠拢，现代、简约，动画流畅，操作方便，主题突出；
2. 支持 i18n；
3. 组件和配色做成 token，方便以后统一风格；
4. 可以自选字体，终端字体和界面字体分开选。

限制来自三方面。一是 mygo 本身：`ui.Theme` 是扁平结构体，没有阴影、动效、字号阶梯；内置的 Sidebar、Select、Modal 带 AppKit 风格的强调色填充和写死的阴影。二是终端和 WebView：改变尺寸代价高，终端每改一次都会让 tmux 整屏重绘。三是不变量 4：agent 的动作不能抢焦点、不能切标签。

我们做了三个方向的样稿，用户从中选定：

- A 暖层：贴近 Claude Desktop 的分层；
- B 浮岛：圆角面板浮在深底上；
- C 专注：窄栏加 agent 动态流。

样稿在 `docs/DESIGN.md` 开头的画布链接里。

## 决定

- **布局用 B 浮岛，再加上 C 的 agent 动态流，做成右栏底部的抽屉。**
  - 抽屉永远是叠在预览上的浮层，有五种状态：动态条、探出、展开、铺满、退到状态条。
  - agent 最多只能让抽屉探出；展开抽屉、切换标签、打开右栏都只能由用户来做。
  - 终端和右栏的尺寸都不做动画。
- **强调色定为窑红 `#D3654C`**，由 Claude 的陶土色 `#D97757` 微调而来，只用来表示"需要你处理"。主要按钮和开关用反色。强调色用作文字时换成按对比度算出来的 ink 版本。
- **token 分三层**（原始、语义、组件），集中放在 `internal/ui/theme`：
  - 每帧解析出 token，再调用 `c.SetTheme` 映射给内置控件，内置控件的 Accent 映射成反色；
  - 组件通过以主题指针为 key 的注册表拿到 token；
  - 终端配色由同一套 token 生成，第一版不开放 Ghostty 主题；
  - 主题包以外不写颜色字面量。
- **字体**：
  - 内嵌子集化的 Inter（界面）和 JetBrains Mono（终端），都是 OFL 许可，用 `ui.RegisterFont` 注册；子集化时把字体文件里的家族名改成 `glaterm Sans` / `glaterm Mono`，不和用户装的同名字体冲突；
  - 中文回退到系统的 Microsoft YaHei UI，不内嵌；
  - 界面字体和终端字体分开设置，前者写进 `ui.Theme.Font`，后者用 `Terminal.SetFont`；
  - 界面字号默认 13，所有字号按它的倍数计算。
- **窗口**：`TitleBarHidden`，保留系统的窗口按钮和 Snap Layouts；窗口不透明，不用 Mica。
- **i18n**：
  - 用 mygo 自带的目录（ARB 风格 JSON 加 ICU MessageFormat，用 `mygo generate` 生成访问函数）；
  - 源语言是 en，zh-Hans 必须完整；
  - 只翻译 Windows 界面，helper、协议、hook 的输出保持英文。
- **组件**：会话列表、按钮、分段控件、开关、下拉、弹出层、对话框、toast、三栏布局都基于 mygo 的 `*Base` 控件自己画。
- **agent 请求的界面**：确认、隐私输入、选择文件都做成不模态的卡片，不用 Modal。
- **快捷键**默认一律用 Ctrl+Shift 组合：窗口快捷键先于终端收到按键，Ctrl+K（shell 的 kill-line）、Ctrl+B（tmux 前缀）这类按键不能占用。命令面板是 Ctrl+Shift+P。

具体数值和规则写在 `docs/DESIGN.md`，以后调整数值改 DESIGN.md 就行。推翻上面的决定才需要写新的 ADR。

## 后果

- 内置的 Sidebar、Select、Modal、Split 基本不用，要多写十来个基于 Base 的组件。好处是外观和动效完全由 token 控制。
- 需要一个小的 `colorx` 包（OKLab 转换、WCAG 对比度），以及几项测试：对比度、颜色字面量扫描、i18n 目录完整性、焦点不被抢。
- S1 把拼好的英文存在状态里，移植进正式代码时要改成枚举和结构化数据，到 view 里再生成文字。
- 现有的 e2e 和无窗口测试按英文文字断言。切换语言以后，要么固定 locale，要么改成按元素 key 断言。
- exe 增加约 600 KB 的字体。中文显示依赖系统自带的雅黑；Windows 10、11 都有。`RegisterFont` 要求 Windows 10 1703 及以上。
- 抽屉的前提是"WebView 上方的浮层能正常绘制和接收点击"。S5 在 Windows 真机上实测通过：mygo 用视觉托管把网页压在自己的帧下面，指针由宿主按浮层的位置分发，没有 airspace 问题。原定的退路（抽屉出现时把 WebView 缩到抽屉上沿）实测更差，WebView 变大时会闪，不实现。弹出层的进出动画能不能播放还要实测（`ui.Tester`），测不通就自己维护关闭状态。

## 考虑过的其他方案

- **A 暖层**：最像 Claude Desktop，但三栏之间层次弱，终端不够突出。
- **C 专注**：动态流做主角、右栏窄，网页预览的空间不够。它的动态流被吸收进了 B。
- **动态流和预览并排或上下分栏**：会改变 WebView 的尺寸，预览可用的高度也被长期占掉。
- **用 Claude 原色 `#D97757` 或系统强调色做强调色**：原色和 Claude 的品牌色完全一样；系统强调色因人而异，没法保证"红色就表示在等你"。系统强调色保留为可选项。
- **只用系统字体（Segoe UI Variable 加 Cascadia Mono）**：不增加体积，但不同机器、Windows 10 和 11 之间外观不一致，Segoe UI Variable 在 `FontFamilies()` 里的名字也还没确认。系统字体保留为可选项。
- **Mica 半透明背景**：只在 Win11 22H2 及以上可用，要求页面透明，还会影响终端文字的 ClearType 效果。
- **让终端配色可以单独选 Ghostty 主题**：插件支持，但会和应用的暖色产生接缝。以后作为高级选项再加。
