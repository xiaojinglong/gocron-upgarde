# Vue 前端第三方许可核对

**发布时随前端资源及含这些资源的二进制包提供 [NOTICES.txt](NOTICES.txt)**，并让仅通过浏览器取得 JS/CSS 的用户也能找到通知。不要只放源码仓库链接。本文覆盖 npm 依赖和当前 Vite 构建，不代表所有上游代码、专利或商标已获独立法律审查。

## 范围和读法

- [inventory.md](inventory.md) 覆盖 [package-lock.json](../../../web/vue/package-lock.json) 除应用自身以外的全部 163 个安装项（163 个不同的包名/版本组合），含 9 个直接依赖、154 个传递依赖、29 个标为 `optional` 的可选项。按清单声明计：MIT 144、MPL-2.0 12、BSD-3-Clause 3、Apache-2.0 2、BSD-2-Clause 1、ISC 1。这不是每个包内嵌代码的许可总表。
- 直接依赖按根清单分为 `prod` 6 个和 `dev` 3 个；传递依赖按锁文件分为 `prod` 121 个（未标 dev 或 devOptional）、`dev` 29 个、`devOptional` 4 个（同时可沿开发路径及可选路径到达）。Flags 单列保留 `peer`、`optional`、`devOptional`，例如直接开发依赖 Vite 同时带 `devOptional` 和 `peer` 标记。安装分类不等于浏览器分发范围。
- 包名链接指向锁定的 npm 归档。按锁文件 SHA-512 校验后逐项比对包清单中的名称、版本、SPDX 声明。`@popperjs/core` 是安装别名，实际包为 `@sxzz/popperjs-es@2.11.8`。文本编号指向通知文件中的包名、版本和归档相对路径；相同文本合并，统一换行，去掉行末空白、首尾空行和 UTF-8 BOM。按文件名收集 LICENSE、COPYING、NOTICE、PATENTS、第三方声明等，包含压缩的 confbox 通知、Playwright 附带的各个许可文件，以及两个代理包 README 中的 MIT 原文。没有逐行审查所有源码或逆向分析原生二进制。

## 浏览器实际范围

下文的构建哈希只覆盖 Vite 在内存中生成的资源。执行 `npm run build` 时，[构建配置](../../../web/vue/vite.config.js) 还会在写盘阶段把项目许可证、来源声明及 npm 通知复制到 `dist` 根目录。[调度器首页](../../../internal/routers/routers.go) 通过 HTTP `Link` 响应头列出 `/public/LICENSE.txt`、`/public/NOTICE.txt` 和 `/public/THIRD-PARTY-NOTICES.txt`。发布前请在实际部署地址逐一下载，核对内容与 [LICENSE](../../../LICENSE)、[NOTICE](../../../NOTICE)、[NOTICES.txt](NOTICES.txt) 一致；仅检查 HTTP 状态码可能漏掉返回首页的错误路由。

Vite 生产构建得到 HTML、JS、CSS 各一份，清单末尾记录 SHA-256。`module` 指输出 chunk 模块表中出现的 41 个 npm 包，含 Element Plus 样式和 `@element-plus/icons-vue` 图标；`helper` 另计 3 个注入辅助代码的工具来源（Vite、Rolldown、Vue 插件），不代表工具整体被分发。44 项均有许可文本，42 项声明 MIT，`qs`、`normalize-wheel-es` 声明 BSD-3-Clause。`—` 表示未在该表中直接观察到，不排除重导出、内嵌代码及构建变换，例如 `vue` 入口最终体现为 `@vue/runtime-*` 等模块。因此通知文件保守收录全部依赖。

CSS 内的 PNG 与 `element-plus/dist/index.css` 内的图片一致。JS 仅含校验验证码用的 PNG data URL 前缀（[login.vue](../../../web/vue/src/pages/user/login.vue)），不是另一张静态图片；未发现 `src/assets/logo.png` 进入本次构建。源码仓库中独立图片、商标及运行时从服务端取得的内容不由 npm 许可覆盖。

## 发布条件和待确认事项

1. MIT 和 ISC 保留版权、授权及免责声明。BSD 保留版权、条件和免责条款，二进制随附在文档或其他材料中；BSD-3-Clause 不允许未经许可借原作者或贡献者名义背书。`normalize-wheel-es@1.2.0` 源映射中的 Facebook 头注提及额外 PATENTS 授权，但归档没有该文件；已收录头注，不推定取得额外专利授权。
2. 不要将 `node_modules`、构建环境或浏览器测试工具打进常规发布包。`lightningcss@1.33.0` 及 11 个平台包为 **MPL-2.0**，本次未见其模块进入浏览器资源。仅用工具生成 CSS 不等于分发工具。若另行分发覆盖文件或其可执行形式，应保留通知、按 MPL 提供对应源码（包括对覆盖文件的修改），告知接收者如何获取，且不得限制其 MPL 权利。若分发 Apache-2.0 组件，附许可、保留适用归属和 NOTICE、显著标记修改文件并注意专利条款。工具内嵌声明另含 0BSD、CC0 等；Lodash 的 CC0 说明针对文档示例，不替代库本身的 MIT。
3. 15 个可选原生 `@rolldown/binding-*` 包只声明 MIT，未附独立文本；已提供同版本同项目 `rolldown@1.4.0` 的许可及第三方通知作参考（WASM 包自身附文本）。`lodash-unified@1.0.3` 仅有 MIT 元数据，作者列为 Jack Works；其 ESM 入口仅重导出 `lodash-es`，未观察到独立输出模块。另行分发这些包前需确认权利人通知及原生组件完整许可。`@vue/devtools-api@6.6.4` 缺包内许可，已按 npm `gitHead` 补录[对应提交的根许可](https://github.com/vuejs/vue-devtools/blob/df6ab6bb7791a7a525a97990de73b3ea5e9a1941/LICENSE)。

## 复核

在仓库根目录，使用 Python 3.10+、Node.js 24+，先按锁文件在 `web/vue` 准备可信的完整构建依赖，再运行：

```sh
python scripts/audit-npm-licenses.py --check
```

脚本读取 npm 本地缓存（自定义位置可设置 `npm_config_cache`），缺包则联网读取 npm 官方归档；另需访问上述 GitHub 原文。它执行项目 Vite 配置和插件，采用 `write:false`，不安装依赖或写出前端产物。省略 `--check` 可重新生成清单和通知。锁文件、前端源码或构建环境变更后请重新核对统计、例外、构建哈希与实际发布包；`--check` 比较重生成的两个文件，不检查打包流程是否附带通知。
