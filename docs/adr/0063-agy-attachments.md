# ADR-0063 agy 的附件：图片路径单独粘贴成附件，等输入框上方的附件行；带附件的消息要有文字

- 状态：已采纳（用户 2026-11-17 要求真正支持 agy 的附件；第 3 级的结果见文末"验证结果"，第 4、5 级待验证；§3、§6 的"工具结果的图片不做"已被 ADR-0090 取代）
- 日期：2026-11-17

## 背景

ADR-0061 第一版的 agy 没有附件：`proto.Agents` 不声明 `ChatAttachments`，serve 对带附件的 `chat.send` 回 `unsupported`，记录里用户行的图片数恒为 0。桌面因此不给 agy 回形针；手机的输入框却对所有 agent 都显示"+"，选了图片发出去就失败，也不说原因（pi 一样）。

S25 只知道单独粘贴的图片路径会成为附件（记录的 `USER_INPUT.media`），没测输入框里的样子、时机、别的文件类型和只有附件时会怎样。2026-11-17 用户要求真正支持 agy 的附件，并同意补测在 `~/.gemini` 里留下测试对话。

## 实测（2026-11-17，agy 1.5.9，假 HOME、私有的 tmux socket，120×40，另测 44 列）

- **样子**：单独一次括号粘贴的图片路径（末尾一个空格，ADR-0025 的写法）不留在输入框里，输入框的上边线紧上方多出一行 `  ▸ 📎 1 media attached (file, 123 B, image/png)  (ctrl+o to expand)`；两个以上写 `  ▸ 📎 2 media attached  (ctrl+o to expand)`。44 列时这一行在右边截断，不折行。Ctrl+O（全局的展开开关）把它展开成 `  ▾ 📎 2 Media(s) attached`、每个文件一行（缩进四格，`1. file · 123 B · image/png`）、`  (ctrl+o to collapse)`。
- **时机**：粘贴后 40～60 ms 内出现，8.6 MB 的 PNG 也一样：这时 agy 只看了文件，转换和上传在提交时做。粘贴图片路径后 50 ms 就贴正文、再过 50 ms 回车，图片照样随这条发出。
- **认什么**：按扩展名，不分大小写：png、jpg、jpeg、gif、webp、bmp、tif、tiff、svg 成为附件，附件行把它们一起数（tif 是审核后补测的）；heic、heif、avif、jfif、apng、jpe、ico、icns、psd、txt、pdf 和不存在的文件留作路径文字（和 ADR-0025 里非图片的附件一样）。内容不是图片的 `.png` 也照收。路径用单引号括起来（含空格）照样认；输入框里已经有文字（前一个非图片附件的路径）时再贴图片路径也认。
- **GIF**：转成 PNG、只留第一帧，输入框里临时显示一行说明（"GIF converted to PNG (first frame only) …"），光标隐藏；贴别的东西后说明消失、光标回来。
- **只有附件**：没有文字时按回车什么都不发，附件留着。Backspace、Ctrl+U、`/clear` 都去不掉它，Esc 一下全部去掉。
- **记录**：提交后附件行消失。`USER_INPUT` 带 `media`（`mime_type`、`uri`），按粘贴的顺序；`uri` 是 `brain/<id>/.user_uploaded/uploaded_media_<毫秒>.<扩展名>`（多张时 `uploaded_media_<k>_<毫秒>`）的绝对路径，没有 `file://`。`<USER_REQUEST>` 里没有路径，`<ADDITIONAL_METADATA>` 里列出这些文件。大的 PNG 存成 JPEG（`image/jpeg`、`.jpg`）。界面里那条消息下面写 `  ▸ 📎 1 image(s) (123 B)  (ctrl+o to expand)`，措辞和待发的附件行不同。

## 决定

### 1. 规格

- agy 声明 `ChatAttachments` 和 `ChatImageWait`。
- `AgentSpec` 新增 `ChatAttachmentsNeedText`：带附件的消息要有文字，只有附件时 TUI 按回车什么都不发。只有 agy 声明；一致性测试要求它同时有 `ChatAttachments`。规则是"带附件就要文字"，不区分图片和别的文件：哪些扩展名 agy 当附件和终端当图片的不完全一样（bmp、tiff、svg），按"带附件"判断不会漏掉只有一个 bmp 的情况，也更好说明。
- `AgentSpec` 新增 `ChatImageNames`：TUI 单独粘贴路径就收作图片附件的扩展名，`ChatImageWait` 等的就是这些，空时是 Claude 的五种（ADR-0042，原来写死在两端的表）。agy 写全它收的九种：附件行的 N 把 bmp、tif、tiff、svg 也数进去，只等 png 那几种的话，先贴的 svg 会替后面还没收下的 png 过关，png 的路径就当成文字发出去。

### 2. serve 读 agy 的附件行

- **图片占位**（`chat.ready` 的 `images`，`chat.send` 第 5 步）：从光标所在行往上，找第一条下一行以 `>` 开头的整行横线，作为输入框的上边线（GIF 的说明把光标藏在下边线上时也这样找）。数它紧上方的附件行：收起的 `  ▸ 📎 <N> media attached` 取 N；上一行是 `  (ctrl+o to collapse)` 时往上找 `  ▾ 📎 <N> Media(s) attached`，中间每行都缩进四格；都不是时 0 个（一般是空行，中断之后可以是历史的最后一行）。找不到上边线、上边线在屏幕第一行、以附件图标开头却读不出数、被窄窗格截短的 `(ctrl+o to collapse)`、展开的形状对不上时认不出，报 `images`。
- **为什么还要等**：附件行出现得很快，等它是为了确认 agy 收下的是附件，而不是把路径当成文字（文件不存在、扩展名它不认）。等不到就停下，状态行写"没能确认 agent 收下了图片"，同 Claude（ADR-0042）。
- **草稿**：发送前上边线紧上方有附件行（或者认不出）算草稿，`chat.ready` 报 `draft`：否则这次发送会把用户留在那里的附件一起带走。agy 没有一键清空（Esc 在运行时是中断，空闲时也不只管附件），不设 `ChatClear`，回终端处理，状态行照旧写"先回终端处理已有草稿"。
- **`chat.ready` 带 `images` 时不查空输入框**（`composer`）：这时框里是这次贴进去的东西（前面非图片附件的路径），GIF 的说明还会把光标藏起来。和 `draft` 一样只在发送前查。Claude 没有 `ChatComposer`，不受影响。
- **`chat.send`**：agent 有 `ChatAttachmentsNeedText`、带附件而整理后的 `text` 为空时回 `invalid_params`，什么都不粘贴。两端的界面先挡住，这一条是兜底。

### 3. Chat 里显示发出的图片

- `USER_INPUT` 的 `media` 里 `mime_type` 是 `image/png`、`image/jpeg`、`image/gif`、`image/webp`（不分大小写）的，按顺序算作用户行的 `images`；别的类型 agy 收了、终端解不了，不算。文字为空、也没有图片时照旧跳过。取代 ADR-0061 的"用户行图片数恒为 0"。
- `chat.image` 省略 `toolId` 时，按同样的数法取第 `image` 个的 `uri`：必须是干净的绝对路径，所在的目录叫 `.user_uploaded`；读法同 Codex 的 `local_image`（ADR-0041：常规文件，按文件头认类型，20 MiB 上限，错误里不带路径）。
- 工具结果里的图片（`logs/media/` 下，`file://` URL）这次不做，结果行照旧不带 `images`。

### 4. 桌面

- 回形针、粘贴和拖放文件随 `ChatAttachments` 出现，上传、卡片和发送的做法同 ADR-0025；贴图片路径后等附件行，同 ADR-0042。
- 有 `ChatAttachmentsNeedText` 时，框里有附件、没有字，发送按钮不亮、回车不发，空框的占位从"发给 Antigravity"换成"附件要配一句话才能发给 Antigravity"。

### 5. 手机

- 输入框的"+"只给有附件能力的 agent（Claude、Codex、agy）。pi 不再显示"+"：以前选了文件发出去会被 serve 回 `unsupported`，不说原因。没有"+"时文字从左边的内边距开始。
- agy 有附件、没有字时同桌面：发送不亮，占位换成同一句话。

### 6. 不做

- 工具结果的图片。
- 在 Chat 里显示 bmp、tif、tiff、svg：agy 收作附件，终端解不了；发送时照样等它们的附件行。
- 替用户清掉 agy 留在输入框上方的附件。

## 后果

- agy 在桌面和手机上都能发图片和文件；Chat 和手机的用户气泡里显示发出的图片。ADR-0061 的"用户行图片数恒为 0"和"不做：附件"被取代。
- agy 只发附件不行，要写一句话。
- 用户在 agy 的终端里贴了图片还没发时，Chat 发不了，要回终端发出或者按 Esc。
- 附件行的措辞和位置不是 agy 承诺的接口：升级后认不出时，发送停在"没能确认 agent 收下了图片"或"先回终端处理已有草稿"，不会把图片丢掉或带走用户的附件。

## 考虑过的其他方案

- **只隐藏手机的"+"**：最省事，但 agy 本来就能收图片，桌面和手机都缺一块。
- **不等附件行**：出现得快，固定等 50 ms 一般也够；但文件不存在或扩展名不认时路径成了文字，发出去才知道。
- **只有图片时替用户补一句话**：改了用户要发的内容。
- **只在"全是图片、没有文字"时拦**：拦不拦跟着扩展名表走，agy 新收的类型表里还没有时，只有它一个附件的消息照样卡在输入框上方。
- **发送前按 Esc 清掉残留的附件**：Esc 在 agy 里不只管附件，运行中是中断；和 `ChatClear` 一样要实测才能放进来。

## 验证结果

2026-11-17，第 3 级（开发机，Linux）：

- **单元和夹具**：读屏夹具 49～57（收起的一个、两个，展开，GIF，非图片附件之后，带文字，发出之后，44 列的一个、两个）给出附件数和草稿；`chat.ready` 带 `images` 的等待、`chat.send` 的各种情况（图片、GIF、先文件后图片、先 svg 后 png、没收下、没有文字、输入框上方留着附件）；认不出的形状（截短的展开提示、上边线在第一行）不当成没有附件；记录里的用户图片（数法、`uri` 不是字符串或缺失的项跳过、只读 `.user_uploaded` 下的文件）；桌面和手机的"要配一句话"。`go test ./...`、两种 `go vet`、`gofmt -l .`、`flutter analyze`、`flutter test` 都过。
- **真实 agy**：开发机上用这次构建的 helper 跑 `serve --stdio`，连 agy 1.5.9 所在的私有 tmux socket（假 HOME）。只有附件、没有文字回 `invalid_params`；在 agy 里手工贴一张图片不发，`chat.ready` 和 `chat.send` 都报 `draft`，什么都没贴；txt、2 MB 的照片、文件名带空格的 PNG 加一句话，0.61 秒发出，记录里两张图（照片存成 JPEG），txt 的路径留在正文里，agy 答对了张数和颜色；`chat.subscribe` 给出这条用户行 `images: 2`，`chat.image` 取回 `image/jpeg` 和 `image/png`，第 3 张 `not_found`。
- **独立核查**：Codex（codex/audit）对未提交的改动做了正确性和不变量核查，找出三处，都已改并补了测试：截短的展开提示行和顶到屏幕第一行的输入框被当成没有附件；先贴的 svg 等替后面还没收下的 png 过关（因此有了 `ChatImageNames`）；`uri` 为 null 或缺失的项被数进图片。补测时发现 `.tif` 也收作附件。
- **截图**：桌面 Chat 带附件没字时的占位，手机的 agy 和 pi 输入框，看过。

没跑：桌面 Chat 经真 SSH 对真实 agy 发一次（第 3 级的 SSH 部分）、Windows 真机（第 4 级）、手机真机和端到端（第 5 级）。
