# 归属、依赖许可及再分发说明

本项目是 [github.com/ouqiang/gocron](https://github.com/ouqiang/gocron) 的独立衍生版本，保留 `Copyright (c) 2017 qiang.ou`。项目自身沿用 [MIT](LICENSE)，详见 [来源声明](NOTICE) 与 [变更说明](docs/changes.md)。MIT 不会替代各组件的原许可，也不代表原作者为本版本背书。

## 依赖清单与结论

| 范围 | 版本、许可和证据 | 发布处理 |
|---|---|---|
| Go 调度器、执行节点及构建辅助程序 | [模块清单、源码获取和许可原文索引](docs/licenses/go/README.md) | 按模块与实际构建范围区分，随发行物提供适用许可、版权、专利和 NOTICE 声明。|
| Vue 及 npm 组件 | [逐项清单](docs/licenses/npm/inventory.md) · [原文合集](docs/licenses/npm/NOTICES.txt) · [范围与例外](docs/licenses/npm/README.md) | 163 个锁定安装项，含 9 个直接依赖。浏览器构建识别到 41 个模块来源及 3 个辅助代码来源，均有文本，声明为 MIT 或 BSD-3-Clause。不要把全部开发工具当成浏览器代码。|

**源码发布**：在本次核对的应用依赖范围内，未见要求把整个 GoCron 改为其他许可证的条件。发布源码仍须保留 MIT 原文、既有版权行及第三方声明。未找到明确随包许可的原 GBK 库 `github.com/Tang-RoseChild/mahonia` 已移除，改用 `golang.org/x/text/encoding/simplifiedchinese`。不要把旧版构建缓存、上游旧前端产物、测试快照、凭据或已签发节点程序混进源码包。

**二进制分发**：MIT、ISC、BSD 等保留版权、条件和免责文字；BSD-3-Clause 不借作者或贡献者名义推广。Apache-2.0 保留适用归属和 NOTICE、附完整许可、标明对覆盖文件的修改，注意专利条款。若使用其他许可的嵌套源码，按各自原文办理。Go 标准库也有独立许可。单文件节点可用 `--licenses` 离线查看归属；调度器发行包和镜像另附文本目录。Web 生产构建提供 `/public/LICENSE.txt`、`/public/NOTICE.txt` 和 `/public/THIRD-PARTY-NOTICES.txt`，独立托管时同样保留这些文件。

**MPL-2.0 源码获取通知 / Source Code Availability**：调度器使用 [go-sql-driver/mysql v1.11.0](https://github.com/go-sql-driver/mysql/tree/v1.11.0)，源代码可从[对应模块归档](https://proxy.golang.org/github.com/go-sql-driver/mysql/@v/v1.11.0.zip)获取。The unmodified MySQL driver is available in Source Code Form under the Mozilla Public License 2.0 at the versioned URL above. 此为文件级义务，不是整个项目改用 MPL。分发者应保证对应源码可获取，建议随版本镜像留存校验过的源码归档；若修改 MPL 文件，应同时公开这些文件对应的修改后源码并更新获取地址，不得限制接收者的 MPL 权利。前端构建工具 `lightningcss` 及其平台包也声明 MPL-2.0，未在当前浏览器模块表中观察到；另发工具时须单独履行。

## 分发前按产物检查

1. **源码和压缩包**：保留根目录 `LICENSE`、`NOTICE`、本说明、`docs/changes.md` 与整个 `docs/licenses/`；不得只保留本项目 MIT。重新生成静态资源并对照锁文件复核。构建工具和开发依赖不要随普通源码包分发。
2. **前端**：15 个可选 Rolldown 原生绑定未独立附许可文本，`lodash-unified` 仅有 MIT 包声明。不要把 `node_modules` 或这些原生组件作为本次成品分发。`normalize-wheel-es` 源头提及 Facebook PATENTS，未据此推定额外专利授权。详见前端例外说明。
3. **容器与外部服务**：应用清单不是镜像 SBOM。重新分发镜像前必须按实际 digest 核对操作系统包、Shell、Go 工具链和缓存源码的许可及对应源码义务。数据库镜像由部署方另行获取，不属于 Go 驱动；不要把 MySQL Server 本身一并当成 MIT 软件发布。未完成镜像级义务核对时仅发布源码与构建说明，不对外推送镜像。
4. **复核范围**：这里记录的是当前工作树、指定依赖版本和选定构建参数下的工程核查，不是无条件法律保证。升级锁文件、更改构建参数、复制第三方素材或更换分发方式后重新核查。独立商标、专利、数据与图片使用权需分别确认。
