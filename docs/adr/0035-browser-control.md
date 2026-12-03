# ADR-0035：浏览器控制经终端里的 CDP 网关，agent-browser 原样使用；标签的控制权在 agent 和用户之间切换

状态：待验证（2026-11-11 定下形态；主干和入口经 S19 实测，下面"还没验证的"待定；已实现，2026-11-11 真机手动走过，还缺 e2e 场景；没做的见 `docs/PROGRESS.md`；"每个会话确认一次"已被 ADR-0136 部分取代：也可以选"所有会话总是允许"，每台服务器确认一次）

## 背景

预览（`preview.open`、`preview.screenshot`）只能让 agent 看页面。要让它操作页面：点、填、读结构、等结果；遇到要登录的页面时请用户登录，登录完再接着做。

操作页面这一层不自己写。[agent-browser](https://github.com/vercel-labs/agent-browser) 是给 agent 用的浏览器 CLI，常驻 daemon 经 CDP 驱动浏览器，可以接已有的浏览器（`--cdp <ws URL>`），文档把 WebView2 列为支持对象。mygo 的 WebView2 认 `WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS`，带 `--remote-debugging-port` 就有 CDP 端点。

接法考虑过两种，都不用：

- **把 WebView2 的调试端口反向转发给服务器。** 工作量最小，但裸 CDP 等于把本机交给服务器上的 agent：`Page.navigate` 到 `file:` 能读本机文件，`DOM.setFileInputFiles` 能把本机文件交给网页，`Browser.setDownloadBehavior` 能往本机任意目录写；端口覆盖整个 WebView2 进程，用户自己的预览和 cookie 都在里面；服务器的回环端口对那台机器上所有用户开放。不变量 4 守不住。
- **命令经通道 A 中转（`phroura browser click …`）。** 权限守得住，但快照、元素引用、等待、iframe 都要自己做，等于不用 agent-browser；而且密码不外泄这件事在命令层拦不干净，网络事件照样进 daemon 的请求日志。

## 决定

**agent-browser 原样跑在服务器上，连的是终端里的 CDP 网关。** 传输是 SSH 的反向转发，策略在终端：网关对客户端装成一个只有它自己标签的浏览器，逐条过滤方法，并在用户接管标签期间挡住命令和事件。

```
服务器：agent-browser ──ws──► 127.0.0.1:<端口>/devtools/browser/<token>
                                   ║ SSH tcpip-forward（终端申请，只绑 127.0.0.1）
终端：                          CDP 网关 ──ws──► WebView2 的调试端口（本机回环）
                                   └─ 标签：右栏里带 agent 标记的 WebView，由终端建
```

### 接入

- **agent 用包装命令**：`phroura browser <agent-browser 的参数…>`。helper 调 `browser.attach` 要到地址，设好 `AGENT_BROWSER_CDP` 和按 Phroura 会话取的 `AGENT_BROWSER_SESSION`，再执行 agent-browser。每条命令都问一次终端，所以 `browser.attach` 对已有端点是幂等的，这种调用不弹卡片、不计入展示类的限流。断线重连后地址变了，下一条命令自然带上新的（S19：旧地址连不上时 agent-browser 自动改连）。
- 不做成 agent-browser 的 provider 插件：插件由 daemon 调用，带的是第一次启动 daemon 的窗格的环境，别的窗格共用同名会话时不会再经过终端，归属和按会话记的授权都对不上（S19）。
- 沙箱开着时 agent-browser 本身就跑不了（它的 CLI 和 daemon 之间走 Unix socket），所以 `phroura browser` 要在沙箱外执行。它不进 Codex 的放行表（ADR-0011：结果会在沙箱外执行 agent 指定的内容），由用户逐次批准或自己加规则。
- token 瞒不住 agent（`agent-browser get cdp-url` 会打印），也不必瞒：它只对这个会话的端点有效。要守的是不进 helper 和终端的正常输出、错误信息、日志和活动记录。
- 通道 A 新增 `browser.attach`：终端为这个会话建一个网关端点，返回服务器回环上的 ws URL。默认级别 `confirm`，卡片写明"允许这个会话的 agent 操作浏览器标签"，可以选"本会话总是允许"。这就是站点授权的第一层：**每个会话确认一次，不按 host 逐个确认。**
- token 是每次 attach 现生成的，放在 URL 路径的最后一段，端点随 SSH 连接结束而失效。服务器回环端口谁都能连，token 是唯一的门。它不进日志和活动记录。
- 网关不用 net/http 接这条监听上的连接：SSH 通道没有 deadline，`Hijack` 不返回（S19）。WebSocket 两端都自己实现，连调试端口时不带 `Origin`。
- 设置里一个总开关，默认关。调试端口由进程启动时的环境变量决定，所以开关在下次启动生效；关着时 `browser.*` 一律 `policy_denied`，WebView2 不带调试端口启动。

### 网关的规则

- **目标**：客户端只看得到本端点建的标签。`Target.getTargets` 的结果和目标事件按它过滤；别的目标 ID 一律当不存在。
- **建标签**：`Target.createTarget` 不转发。终端在右栏建一个带 agent 标记的标签，把它的目标 ID 回给客户端。不切换用户选中的标签（protocol §5.6）。
- **方法**：按方法逐条放行，没列的拒绝。碰本机文件的（`DOM.setFileInputFiles`、`Page.setDownloadBehavior`、`Browser.setDownloadBehavior`）、碰别的标签或全局状态的（`Network.getAllCookies`、`Browser.close`、`Target.createBrowserContext`）、会抢前台的（`Target.activateTarget`、`Page.bringToFront`）不到浏览器：前两类报错，后一类和 `Browser.close`、`Browser.setDownloadBehavior` 回空结果，免得 agent-browser 的固定流程失败（它连上时就会发 `Browser.setDownloadBehavior`，S19 里也是回的空结果）。cookie 属于整个 profile，第一版一律不经网关读写。完整的规则在 protocol §5.7。
- **地址**：命令里的 URL 只放行 http、https 和空白页。标签注册 `OnWillNavigate`，每一次导航不论谁发起都再过一遍：
  - 回环地址只放行本连接隧道的本地端口，规则同 `preview.open`（先建隧道）；别的回环端口是用户这台电脑上的服务，取消。
  - 私有网段和链路本地地址（用户的局域网）第一次到某个 host 时要确认，这是站点授权的第二层。
  - 公网地址放行。
- **上传、下载**第一版不做，对应的方法报错。以后做成经 SFTP 换成服务器上的路径。

### 标签怎么放

agent 的标签不在前台时也要能点、能截图。没布局的 WebView 只能读不能点（S19），所以后台的 agent 标签照常布局、让显示中的内容盖在上面，和 `preview.screenshot` 截后台页面是同一个办法。

### 控制权

每个 agent 标签有两个状态，由网关裁决：

| | agent 驱动 | 用户驱动 |
|---|---|---|
| 客户端的命令 | 按规则转发 | 报错：`the user has control of this tab; wait for it to be handed back` |
| 标签的事件 | 转发 | 不外传 |
| 用户的指针和键盘 | 网页上盖一层挡住，留"接管"按钮 | 正常 |
| `Network`、`Fetch` | 按客户端开的 | 网关替它关掉，交还时按原参数开回 |

- **agent 请求**：通道 A 的 `browser.handoff`，`input` 级，带一句理由（经文本清洗）。卡片上"接管"把标签交给用户并显示它（这是用户自己点的，不算抢焦点），之后卡片留一个"交还"；点了交还，请求返回，agent 继续。等待、过期、取回结果走 §5.4；过期后标签仍归用户，直到用户交还。
- **用户随时可以接管**，不需要 agent 请求；用户说了算。
- **关掉 `Network` 是为了密码**：登录表单的 POST 体在 `Network.requestWillBeSent` 里，不关的话交还后 agent 从请求日志里读得到。`Fetch` 必须关，否则客户端装的拦截会把用户的请求卡住。
- **交还之后 agent 拿到的是已登录的会话**，页面上的一切它都读得到。这是功能本身，卡片上写明。
- agent 的标签和预览共用一个 WebView2 profile，不隔离 cookie（用户定的）。

## 不做

- 不把调试端口本身交给服务器，哪怕带 token。
- 不让 agent 接管用户自己开的预览标签；要操作就自己开一个。
- 不做有头模式的"看着 agent 操作"的特效（光标轨迹之类）。

## 依据

S19（`spikes/19-cdp-gateway/`）：agent-browser 0.42.0 经原型网关操作 Windows 真机上的 WebView2 157，接入、目标隔离、建标签、点击和按键、截图、拒绝的方法、接管和交还、密码不进请求日志、sshd 的 `tcpip-forward` 都跑通。几条和预想不一样的写在它的 README 里，这里用到的有：WebView2 上 `Target.createTarget` 其实会成功，但建出来的不归终端管；mygo 的 `Untrusted` 页不注册 `OnWillNavigate` 就拒绝一切跨源导航，注册之后它是每次导航的必经之处；没布局的标签点不动。

## 还没验证的

- agent 的输入确实不动键盘焦点（要第 4 级带断言的场景）。
- 真人在接管期间用键鼠操作；跨源 iframe、弹窗、JS 对话框。
- 右栏收起、窗口最小化时后台标签还能不能操作。
- 调试端口用随机端口时怎么取到（`DevToolsActivePort`），以及 mygo 能不能公开按 WebView 的 CDP 调用，那样就不用开端口。
- 断线重连后，旧端点建的标签归谁。第一版留给用户，agent 重新 attach 拿到的是空的。

## 顺序

1. `docs/protocol.md`：`browser.attach`、`browser.handoff`、权限表、CLI（`phroura browser`）。
2. helper 的包装命令；agent-browser 没装时给出安装提示。
3. 网关进 `internal/`（按方法的放行表、对假浏览器的测试、不变量 3 的 sentinel 测试覆盖 token）。
4. 右栏的 agent 标签、挡板、接管和交还的卡片（先读 DESIGN）。
5. Windows 真机场景。
