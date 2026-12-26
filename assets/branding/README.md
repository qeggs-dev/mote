# mote 品牌资产 · FOLDWING（无眼原版）

mote 的官方标志：原版 **FOLDWING 折纸雀**，按用户确认去掉眼睛与眼眶，保留原来的折面、纵向渐变与珊瑚喙。

> One sheet. Quietly able. —— 单纸成雀，轻巧、完整、自足。

## 设计

- **剪影**：一张纸折出的上扬飞雀；原版 B 的折面结构原样保留，不画眼睛/瞳孔/眼眶弧线。
- **语义**：单张纸 → 轻量、自包含的单文件 Agent；振翅与指向光束的喙 → 主动行动；没有拟人眼睛，让剪影自己说话。
- **原创来源**：`mote Logo v2` 独立设计会话（p29-logo-designer）原创绘制；最终稿由源几何重绘去掉 eye circle，不是擦图。未引用第三方商标/图标/素材，未使用 DSH 鲸标或近似官方视觉。
- **网格**：1024 × 1024；superellipse（n=5）squircle 透明圆角。

## 调色板

| 用途 | 颜色 |
|---|---|
| 深湖青底（上 → 中 → 下渐变） | `#0B4650` → `#073942` → `#052C35` |
| 米纸白（主体、主翼） | `#FBF5E9` |
| 浅折面（胸部） | `#DCEBDE` |
| 内翼折面 | `#D5E8DC` |
| 雾青（远翼、尾） | `#A8DBD1` |
| 珊瑚喙 | `#FF8A5B` |

## 文件

- `mote-logo.svg` — 矢量源（1024 viewBox，squircle clipPath、纵向渐变与 7 个折面多边形；无脚本、无外链）。
- `mote-1024.png` — 1024 RGBA master；`mote-{16,24,32,48,64,128,256,512}.png` — 多尺寸透明 PNG。
- `mote.ico` — Windows 多分辨率图标（16 / 24 / 32 / 48 / 64 / 128 / 256）。
- `internal/clientweb/assets/logo.svg`、`internal/clientweb/assets/favicon.ico` — WebUI 顶栏 logo 与 favicon（与上述源同步的字面副本）。
- `cmd/mote/mote_windows.rc`、`cmd/mote/rsrc_windows_amd64.syso`、`cmd/mote/rsrc_windows_arm64.syso` — Windows 可执行文件的图标与版本资源。

## Windows 图标资源重建

`rsrc_windows_amd64.syso` 由 MinGW windres 生成（在仓库根目录执行）：

```powershell
windres --include-dir=. -i cmd\mote\mote_windows.rc -O coff -o cmd\mote\rsrc_windows_amd64.syso
```

`rsrc_windows_arm64.syso` 是同一 COFF resource object 的 ARM64 machine 字段适配（只把 COFF header 的 Machine 从 `0x8664` 改成 `0xAA64`；资源内容与 ADDR32NB relocation 类型一致）。已用 `GOOS=windows GOARCH=arm64 go build` 验证链接成功并含 `.rsrc` section；ARM64 二进制未在本机实跑。

文件名采用 Go 的隐式约束：`_windows_amd64.syso` 只参与 Windows amd64 构建，`_windows_arm64.syso` 只参与 Windows arm64 构建；Linux/其他目标不受影响。
