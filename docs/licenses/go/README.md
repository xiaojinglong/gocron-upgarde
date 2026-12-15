# Go 依赖许可与源代码 / Go dependency notices

发行时请完整保留此目录，包括 `texts/` 中的许可证、专利授权和 NOTICE。各模块按各自条款授权，不因主程序许可而改变。

**MySQL 驱动源代码 / Source availability (MPL-2.0).** This distribution uses the unmodified
`github.com/go-sql-driver/mysql` v1.11.0. The complete source of the covered files is available free of charge
under MPL-2.0: [下载对应版本源代码 / source ZIP](https://proxy.golang.org/github.com/go-sql-driver/mysql/@v/v1.11.0.zip).
也可运行 `go mod download -json github.com/go-sql-driver/mysql@v1.11.0`。若修改驱动文件，须另行提供实际发行版本的受覆盖源文件、保留声明并更新此链接；请在每次发布时验证下载可用性。

## 范围和证据

- [Go go1.27.5](https://go.googlesource.com/go/+/refs/tags/go1.27.5/) runtime / standard library: BSD-3-Clause · [LICENSE](texts/911f8f578293.txt) · [PATENTS](texts/96f408bfae65.txt)。下表不重复计算标准库。
- `go.mod` 的 34 项要求（直接 23，间接 11）：31 项进入至少一个命令的编译依赖，0 项仅见于其他普通包，0 项仅见于测试，3 项未在所查包中使用。直接或间接以 `// indirect` 为准，与是否编译独立。
- `go list -mod=readonly -deps ./cmd/gocron` 和 `./cmd/node`，CGO_ENABLED=0、默认标签。**all** 指下列四个目标均选中，— 指均未选中。按包编译依赖计，不代表链接器保留每个符号。其他普通包和测试分别用 Linux/amd64 的 `go list -deps ./...` 与 `go list -deps -test ./...` 差集识别。不同平台、标签、CGO 或另行引入的工具需重审。
- 模块名链接为与仓库 `go.sum` 的 h1 一致的版本归档；许可链接文字是归档内路径，文件名取原文 SHA-256 前 12 位，相同原文共享。共 35 份不同文本。保留 gRPC NOTICE 和各 PATENTS。Xorm 系列 BSD 模板中的占位符按原文保留。压缩库根许可汇编了多种条款，并非任选一种。
- 已移除无根许可文件的旧依赖 `github.com/Tang-RoseChild/mahonia`，本清单不对旧版产物作授权判断。此处不包括前端、基础镜像、系统组件或其他独立工具。

| Target | gocron | gocron-node |
| --- | ---: | ---: |
| linux/amd64 | 29 | 15 |
| linux/arm64 | 29 | 15 |
| darwin/amd64 | 29 | 15 |
| windows/amd64 | 29 | 16 |

## 模块 / Modules

| Module / source | Version | go.mod | Scope | gocron | gocron-node | Root license | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [cloud.google.com/go](https://proxy.golang.org/cloud.google.com/go/@v/v0.123.0.zip) | v0.123.0 | indirect | requirement only | — | — | Apache-2.0 | [LICENSE](texts/cfc7749b96f6.txt) |
| [filippo.io/edwards25519](https://proxy.golang.org/filippo.io/edwards25519/@v/v1.2.0.zip) | v1.2.0 | indirect | command | all | — | BSD-3-Clause | [LICENSE](texts/2d36597f7117.txt) |
| [github.com/Unknwon/com](https://proxy.golang.org/github.com/!unknwon/com/@v/v0.0.0-20190321035513-0fed4efef755.zip) | v0.0.0-20190321035513-0fed4efef755 | indirect | command | all | all | Apache-2.0 | [LICENSE](texts/9ff562631a04.txt) |
| [github.com/cihub/seelog](https://proxy.golang.org/github.com/cihub/seelog/@v/v0.0.0-20170130134532-f561c5e57575.zip) | v0.0.0-20170130134532-f561c5e57575 | direct | command | all | all | BSD-3-Clause | [LICENSE.txt](texts/c0272b9526f5.txt) |
| [github.com/go-gomail/gomail](https://proxy.golang.org/github.com/go-gomail/gomail/@v/v0.0.0-20160411212932-81ebce5c23df.zip) | v0.0.0-20160411212932-81ebce5c23df | direct | command | all | — | MIT | [LICENSE](texts/13b39bb3381d.txt) |
| [github.com/go-macaron/binding](https://proxy.golang.org/github.com/go-macaron/binding/@v/v0.0.0-20170611065819-ac54ee249c27.zip) | v0.0.0-20170611065819-ac54ee249c27 | direct | command | all | — | Apache-2.0 | [LICENSE](texts/9ff562631a04.txt) |
| [github.com/go-macaron/gzip](https://proxy.golang.org/github.com/go-macaron/gzip/@v/v0.0.0-20160222043647-cad1c6580a07.zip) | v0.0.0-20160222043647-cad1c6580a07 | direct | command | all | — | Apache-2.0 | [LICENSE](texts/73ba74dfaa52.txt) |
| [github.com/go-macaron/inject](https://proxy.golang.org/github.com/go-macaron/inject/@v/v0.0.0-20160627170012-d8a0b8677191.zip) | v0.0.0-20160627170012-d8a0b8677191 | indirect | command | all | all | Apache-2.0 | [LICENSE](texts/73ba74dfaa52.txt) |
| [github.com/go-macaron/toolbox](https://proxy.golang.org/github.com/go-macaron/toolbox/@v/v0.0.0-20180818072302-a77f45a7ce90.zip) | v0.0.0-20180818072302-a77f45a7ce90 | direct | command | all | — | Apache-2.0 | [LICENSE](texts/9ff562631a04.txt) |
| [github.com/go-sql-driver/mysql](https://proxy.golang.org/github.com/go-sql-driver/mysql/@v/v1.11.0.zip) | v1.11.0 | direct | command | all | — | MPL-2.0 | [LICENSE](texts/fab3dd6bdab2.txt) |
| [github.com/go-xorm/builder](https://proxy.golang.org/github.com/go-xorm/builder/@v/v0.3.4.zip) | v0.3.4 | indirect | command | all | — | BSD-3-Clause | [LICENSE](texts/a0d66bad2d47.txt) |
| [github.com/go-xorm/core](https://proxy.golang.org/github.com/go-xorm/core/@v/v0.6.2.zip) | v0.6.2 | direct | command | all | — | BSD-3-Clause | [LICENSE](texts/1cf12988ee58.txt) |
| [github.com/go-xorm/xorm](https://proxy.golang.org/github.com/go-xorm/xorm/@v/v0.7.1.zip) | v0.7.1 | direct | command | all | — | BSD-3-Clause | [LICENSE](texts/41289a3aae88.txt) |
| [github.com/golang-jwt/jwt/v5](https://proxy.golang.org/github.com/golang-jwt/jwt/v5/@v/v5.4.0.zip) | v5.4.0 | direct | command | all | — | MIT | [LICENSE](texts/fe26ca41577b.txt) |
| [github.com/golang/protobuf](https://proxy.golang.org/github.com/golang/protobuf/@v/v1.5.4.zip) | v1.5.4 | direct | command | all | all | BSD-3-Clause | [LICENSE](texts/8778a9fc1eaf.txt) |
| [github.com/jakecoffman/cron](https://proxy.golang.org/github.com/jakecoffman/cron/@v/v0.0.0-20190106200828-7e2009c226a5.zip) | v0.0.0-20190106200828-7e2009c226a5 | direct | command | all | — | MIT | [LICENSE](texts/8f6505814787.txt) |
| [github.com/klauspost/compress](https://proxy.golang.org/github.com/klauspost/compress/@v/v1.19.2.zip) | v1.19.2 | indirect | command | all | — | BSD-3-Clause + Apache-2.0 + MIT | [LICENSE](texts/0d9e582ee4bf.txt) |
| [github.com/konsorten/go-windows-terminal-sequences](https://proxy.golang.org/github.com/konsorten/go-windows-terminal-sequences/@v/v1.0.1.zip) | v1.0.1 | indirect | command | — | windows/amd64 | MIT | [LICENSE](texts/95b8ef9c4137.txt) |
| [github.com/lib/pq](https://proxy.golang.org/github.com/lib/pq/@v/v1.12.3.zip) | v1.12.3 | direct | command | all | — | MIT | [LICENSE](texts/97124ae88383.txt) |
| [github.com/ouqiang/goutil](https://proxy.golang.org/github.com/ouqiang/goutil/@v/v1.1.1.zip) | v1.1.1 | direct | command | all | all | Apache-2.0 | [LICENSE](texts/c71d239df917.txt) |
| [github.com/rakyll/statik](https://proxy.golang.org/github.com/rakyll/statik/@v/v0.1.6.zip) | v0.1.6 | direct | command | all | — | Apache-2.0 | [LICENSE](texts/7ec9661a8afa.txt) |
| [github.com/sirupsen/logrus](https://proxy.golang.org/github.com/sirupsen/logrus/@v/v1.4.2.zip) | v1.4.2 | direct | command | — | all | MIT | [LICENSE](texts/51a0c9ec7f8b.txt) |
| [github.com/urfave/cli](https://proxy.golang.org/github.com/urfave/cli/@v/v1.20.0.zip) | v1.20.0 | direct | command | all | — | MIT | [LICENSE](texts/da277af11b85.txt) |
| [golang.org/x/crypto](https://proxy.golang.org/golang.org/x/crypto/@v/v0.61.0.zip) | v0.61.0 | direct | command | all | all | BSD-3-Clause | [LICENSE](texts/911f8f578293.txt) · [PATENTS](texts/96f408bfae65.txt) |
| [golang.org/x/net](https://proxy.golang.org/golang.org/x/net/@v/v0.65.0.zip) | v0.65.0 | direct | command | all | all | BSD-3-Clause | [LICENSE](texts/911f8f578293.txt) · [PATENTS](texts/96f408bfae65.txt) |
| [golang.org/x/sys](https://proxy.golang.org/golang.org/x/sys/@v/v0.51.0.zip) | v0.51.0 | indirect | command | all | all | BSD-3-Clause | [LICENSE](texts/911f8f578293.txt) · [PATENTS](texts/96f408bfae65.txt) |
| [golang.org/x/text](https://proxy.golang.org/golang.org/x/text/@v/v0.45.0.zip) | v0.45.0 | direct | command | all | all | BSD-3-Clause | [LICENSE](texts/911f8f578293.txt) · [PATENTS](texts/96f408bfae65.txt) |
| [google.golang.org/genproto/googleapis/rpc](https://proxy.golang.org/google.golang.org/genproto/googleapis/rpc/@v/v0.0.0-20260921155816-b14227669459.zip) | v0.0.0-20260921155816-b14227669459 | indirect | command | all | all | Apache-2.0 | [LICENSE](texts/cfc7749b96f6.txt) |
| [google.golang.org/grpc](https://proxy.golang.org/google.golang.org/grpc/@v/v1.86.0.zip) | v1.86.0 | direct | command | all | all | Apache-2.0 | [LICENSE](texts/cfc7749b96f6.txt) · [NOTICE.txt](texts/693ff28ec216.txt) |
| [google.golang.org/protobuf](https://proxy.golang.org/google.golang.org/protobuf/@v/v1.36.12.zip) | v1.36.12 | direct | command | all | all | BSD-3-Clause | [LICENSE](texts/4835612df009.txt) · [PATENTS](texts/96f408bfae65.txt) |
| [gopkg.in/alexcesaro/quotedprintable.v3](https://proxy.golang.org/gopkg.in/alexcesaro/quotedprintable.v3/@v/v3.0.0-20150716171945-2caba252f4dc.zip) | v3.0.0-20150716171945-2caba252f4dc | indirect | requirement only | — | — | MIT | [LICENSE](texts/13b39bb3381d.txt) |
| [gopkg.in/gomail.v2](https://proxy.golang.org/gopkg.in/gomail.v2/@v/v2.0.0-20160411212932-81ebce5c23df.zip) | v2.0.0-20160411212932-81ebce5c23df | indirect | requirement only | — | — | MIT | [LICENSE](texts/13b39bb3381d.txt) |
| [gopkg.in/ini.v1](https://proxy.golang.org/gopkg.in/ini.v1/@v/v1.42.0.zip) | v1.42.0 | direct | command | all | all | Apache-2.0 | [LICENSE](texts/f6918bd93ffe.txt) |
| [gopkg.in/macaron.v1](https://proxy.golang.org/gopkg.in/macaron.v1/@v/v1.3.2.zip) | v1.3.2 | direct | command | all | all | Apache-2.0 | [LICENSE](texts/c73156629ac2.txt) |

## 子目录与内含副本 / Nested terms

下表也保留未编入的子目录文本以便追溯。selected 表示该目录或下级有包被上述检查选中，不表示目录下所有文件均被使用。toolchain copy 为 Go 自带的副本，不另计入模块总数。

| Source | Path | Terms | Scope |
| --- | --- | --- | --- |
| Go runtime and standard library | [src/vendor/golang.org/x/crypto/LICENSE](texts/911f8f578293.txt) | BSD-3-Clause | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/crypto/PATENTS](texts/96f408bfae65.txt) | PATENTS | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/net/LICENSE](texts/911f8f578293.txt) | BSD-3-Clause | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/net/PATENTS](texts/96f408bfae65.txt) | PATENTS | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/sys/LICENSE](texts/911f8f578293.txt) | BSD-3-Clause | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/sys/PATENTS](texts/96f408bfae65.txt) | PATENTS | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/text/LICENSE](texts/911f8f578293.txt) | BSD-3-Clause | toolchain copy |
| Go runtime and standard library | [src/vendor/golang.org/x/text/PATENTS](texts/96f408bfae65.txt) | PATENTS | toolchain copy |
| cloud.google.com/go | [third_party/pkgsite/LICENSE](texts/14a34c4db2d2.txt) | BSD-3-Clause | not selected |
| github.com/klauspost/compress | [gzhttp/LICENSE](texts/2252a5b1e2b1.txt) | Apache-2.0 | not selected |
| github.com/klauspost/compress | [internal/lz4ref/LICENSE](texts/6a358d2540ca.txt) | BSD-3-Clause | not selected |
| github.com/klauspost/compress | [internal/snapref/LICENSE](texts/f69f157b0be7.txt) | BSD-3-Clause | not selected |
| github.com/klauspost/compress | [s2/LICENSE](texts/08683b14bda8.txt) | BSD-3-Clause | not selected |
| github.com/klauspost/compress | [s2/cmd/internal/filepathx/LICENSE](texts/8582c87d9a6b.txt) | MIT | not selected |
| github.com/klauspost/compress | [s2/cmd/internal/readahead/LICENSE](texts/10fa24a602fd.txt) | MIT | not selected |
| github.com/klauspost/compress | [snappy/LICENSE](texts/f69f157b0be7.txt) | BSD-3-Clause | not selected |
| github.com/klauspost/compress | [snappy/xerial/LICENSE](texts/d4ff111fa30a.txt) | MIT | not selected |
| github.com/klauspost/compress | [zstd/internal/xxhash/LICENSE.txt](texts/f566a9f97bac.txt) | MIT | not selected |

## 仅模块图 / Graph metadata only

`go list -mod=readonly -m all` 包括主模块和 109 个外部模块。除上述明确要求外，以下 75 项仅见于传递模块图，未提供上述编译或测试包。版本元数据不是分发源码或二进制的证据；未将其源码许可纳入本次审查，如实际引入须重新核对。

| Indirect module | Selected version |
| --- | --- |
| cel.dev/expr | v0.25.3 |
| cloud.google.com/go/auth | v0.16.4 |
| cloud.google.com/go/auth/oauth2adapt | v0.2.8 |
| cloud.google.com/go/compute/metadata | v0.10.0 |
| cloud.google.com/go/iam | v1.5.2 |
| cloud.google.com/go/monitoring | v1.24.2 |
| cloud.google.com/go/storage | v1.56.0 |
| github.com/GoogleCloudPlatform/opentelemetry-operations-go/detectors/gcp | v1.38.0 |
| github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/metric | v0.53.0 |
| github.com/GoogleCloudPlatform/opentelemetry-operations-go/internal/resourcemapping | v0.53.0 |
| github.com/cespare/xxhash/v2 | v2.3.0 |
| github.com/cncf/xds/go | v0.0.0-20260202195803-dba9d589def2 |
| github.com/cockroachdb/apd | v1.1.0 |
| github.com/davecgh/go-spew | v1.1.1 |
| github.com/denisenkom/go-mssqldb | v0.0.0-20181014144952-4e0d7dc8888f |
| github.com/envoyproxy/go-control-plane | v0.14.0 |
| github.com/envoyproxy/go-control-plane/envoy | v1.40.1-0.20261014170222-9c4befd3c419 |
| github.com/envoyproxy/go-control-plane/ratelimit | v0.1.0 |
| github.com/envoyproxy/protoc-gen-validate | v1.3.3 |
| github.com/felixge/httpsnoop | v1.0.4 |
| github.com/go-jose/go-jose/v4 | v4.1.5 |
| github.com/go-logr/logr | v1.4.4 |
| github.com/go-logr/stdr | v1.2.2 |
| github.com/go-xorm/sqlfiddle | v0.0.0-20180821085327-62ce714f951a |
| github.com/golang/glog | v1.2.5 |
| github.com/golang/snappy | v0.0.4 |
| github.com/google/go-cmp | v0.7.0 |
| github.com/google/martian/v3 | v3.3.3 |
| github.com/google/s2a-go | v0.1.9 |
| github.com/google/uuid | v1.6.0 |
| github.com/googleapis/enterprise-certificate-proxy | v0.3.6 |
| github.com/googleapis/gax-go/v2 | v2.15.0 |
| github.com/gopherjs/gopherjs | v0.0.0-20181103185306-d547d1d9531e |
| github.com/jackc/fake | v0.0.0-20150926172116-812a484cc733 |
| github.com/jackc/pgx | v3.2.0+incompatible |
| github.com/jtolds/gls | v4.2.1+incompatible |
| github.com/kr/pretty | v0.1.0 |
| github.com/kr/pty | v1.1.1 |
| github.com/kr/text | v0.1.0 |
| github.com/mattn/go-sqlite3 | v1.10.0 |
| github.com/pkg/errors | v0.8.0 |
| github.com/planetscale/vtprotobuf | v0.6.1-0.20240319094008-0393e58bdf10 |
| github.com/pmezard/go-difflib | v1.0.0 |
| github.com/satori/go.uuid | v1.2.0 |
| github.com/shopspring/decimal | v0.0.0-20180709203117-cd690d0c9e24 |
| github.com/smartystreets/assertions | v0.0.0-20190116191733-b6c0e53d7304 |
| github.com/smartystreets/goconvey | v0.0.0-20181108003508-044398e4856c |
| github.com/spiffe/go-spiffe/v2 | v2.8.2 |
| github.com/stretchr/objx | v0.1.1 |
| github.com/stretchr/testify | v1.3.0 |
| github.com/zeebo/errs | v1.4.0 |
| github.com/ziutek/mymysql | v1.5.4 |
| go.opentelemetry.io/auto/sdk | v1.2.1 |
| go.opentelemetry.io/contrib/detectors/gcp | v1.46.0 |
| go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc | v0.61.0 |
| go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp | v0.61.0 |
| go.opentelemetry.io/otel | v1.47.0 |
| go.opentelemetry.io/otel/log | v1.47.0 |
| go.opentelemetry.io/otel/metric | v1.47.0 |
| go.opentelemetry.io/otel/sdk | v1.47.0 |
| go.opentelemetry.io/otel/sdk/metric | v1.47.0 |
| go.opentelemetry.io/otel/trace | v1.47.0 |
| golang.org/x/mod | v0.43.0 |
| golang.org/x/oauth2 | v0.37.0 |
| golang.org/x/sync | v0.25.0 |
| golang.org/x/term | v0.49.0 |
| golang.org/x/time | v0.12.0 |
| golang.org/x/tools | v0.53.0 |
| gonum.org/v1/gonum | v0.17.0 |
| google.golang.org/api | v0.247.0 |
| google.golang.org/appengine | v1.4.0 |
| google.golang.org/genproto | v0.0.0-20250603155806-513f23925822 |
| google.golang.org/genproto/googleapis/api | v0.0.0-20260921155816-b14227669459 |
| gopkg.in/check.v1 | v1.0.0-20180628173108-788fd7840127 |
| gopkg.in/stretchr/testify.v1 | v1.2.2 |

## 复核 / Reproduction

在源码根目录运行 `python scripts/audit-go-licenses.py --check`（Python 3.9+、Docker、网络，默认镜像 `golang:1.27-alpine`，可用 `--image` 指定对应工具链）。去掉 `--check` 重新生成；可加 `--cache VOLUME` 只读复用模块缓存。脚本在临时容器中下载并验证模块，按文件名扫描归档中各级许可证、NOTICE、版权和专利文件，遇到未审阅的许可指纹会停止。升级时还应检查新文件头、嵌入资源及源码提供义务。仅凭文件名和指纹不能排除所有特殊条款。
