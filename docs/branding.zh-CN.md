# 品牌标识与主题预设

Suncrow 使用“四鸟逐日”标识：四只鸟围绕暖色日核旋转，外侧是一圈细环。当前版本为
**铜质浮雕（Burnished Copper Relief）**，以实心铜色块、雕刻状羽纹和发亮的核心取代了早期
的线框描边。该标识用于登录页、初始化页、侧边栏和 README。

![Suncrow 标识](../web/public/logo.svg)

## 资源说明

| 路径 | 用途 |
| --- | --- |
| `web/public/logo.svg` | 标识的唯一源文件，修改从这里开始。 |
| `web/public/logo.png` | 512×512 位图回退，用于旧渲染器和 README 预览。 |
| `web/public/logo.webp` | 512×512 WebP 回退，质量 92。 |
| `web/src/app/icon.png` | Next.js 应用图标，必须与 `logo.png` 完全一致。 |
| `web/src/app/favicon.ico` | 浏览器标签页图标，包含 16、32、48、64 px 四档。 |

修改标识时请遵守以下规则：

- 所有位图都从 SVG 重新生成，不要放大旧 PNG。
- favicon 的每一档都应直接从 SVG 渲染。把 512 px PNG 缩小到 16 px 会产生发虚或带色边的
  图标。
- `logo.png`、`logo.webp`、`icon.png`、`favicon.ico` 必须一起更新，否则登录页、侧边栏、
  安装图标和标签页图标会不一致。
- 提交前在深色背景上检查透明边缘。

Next.js 会给输出的图标 URL 附加内容哈希，因此新构建通常会产生新地址。但已经打开的标签页
可能继续显示旧图标，需要刷新或关闭后重新打开。浏览器自动化扩展也可能在标签页上叠加自己的
徽标；那是扩展界面，不是 Suncrow 的 favicon。

## 主题预设

主题预设位于 `web/src/styles/presets/`，列表由 `web/src/lib/preferences/theme.ts` 生成。
默认偏好仍是原来的中性主题：`theme_preset = "default"`，亮色模式。

| 值 | 风格 |
| --- | --- |
| `default` | 原有的中性黑白灰配色。 |
| `brutalist` | 高对比红橙色强调和硬朗边界。 |
| `neon` | 深色底配亮青色强调。 |
| `soft-pop` | 柔和紫色强调。 |
| `suncrow-cyan` | 冷青色强调，保留中性明暗底。 |
| `suncrow-gold` | 与铜质标识呼应的暖铜 / 金色配色。 |
| `suncrow-dawn` | 玫瑰与蜜桃色的晨光，搭配暖象牙底色。 |
| `suncrow-jade` | 安静的茶绿与松柏色，带一点矿物冷感。 |
| `suncrow-dusk` | 靛蓝与紫色暮光，叠加柔和的蓝紫微光。 |
| `suncrow-ember` | 陶土红与余烬橙，落在温暖的石质底色上。 |
| `tangerine` | 橙色强调，整体更轻快。 |

每个预设都同时提供亮色和深色令牌。预设只改变 CSS 自定义属性（颜色、边框、阴影和图表色），
不会改变路由、数据、权限或组件行为。所选预设保存在客户端 Cookie 中，并由主题启动脚本在
首屏绘制前应用。

Suncrow 系列共用 `web/src/styles/suncrow-family.css`。每个预设只负责颜色令牌，共享层统一
处理侧边栏质感、选中导航、卡片表面、主按钮、标签页和额度条。这样 Cyan、Gold、Dawn、Jade、
Dusk、Ember 会保持同一套完成度，以后新增配色也只需补令牌。

## 新增预设

1. 新建 `web/src/styles/presets/<value>.css`。
2. 写入生成器需要的头部注释：

   ```css
   /*
   label: 显示名称
   value: display-name
   */
   ```

3. 在 `:root[data-theme-preset="display-name"]` 下定义亮色配色，在
   `.dark:root[data-theme-preset="display-name"]` 下定义深色配色。值以 `suncrow-` 开头的
   预设会自动继承共享视觉层。
4. 沿用默认主题的语义令牌名称（`--background`、`--foreground`、`--card`、`--primary`、
   `--sidebar-*`、`--chart-*`、各类阴影等），不要在组件中写死颜色。
5. 在 `web/` 目录执行 `npm run generate:presets`，更新生成的预设列表。
6. 在亮色和深色模式下分别检查新预设，然后执行：

   ```bash
   npx tsc --noEmit -p tsconfig.json
   npm run build
   ```
