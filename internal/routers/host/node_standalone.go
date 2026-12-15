package host

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/elf"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/routers/user"
	"gopkg.in/macaron.v1"
)

// Standalone creation needs the assigned database ID in its compiled image but
// must not hold the scheduler mutation lock while compiling. All host form
// writers claim their destination name before checking database uniqueness.
var claimedHostNames sync.Map

func claimHostName(name string) bool {
	_, busy := claimedHostNames.LoadOrStore(strings.ToLower(name), struct{}{})
	return !busy
}

func releaseHostName(name string) { claimedHostNames.Delete(strings.ToLower(name)) }

var errStandaloneBuild = errors.New("standalone node build failed")

// CreateStandalone returns the generated program only after host creation and
// encrypted HMAC key persistence commit together.
func CreateStandalone(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	node, platform, err := readBundleForm(ctx)
	if err != nil {
		bundleFailure(ctx, http.StatusBadRequest, "请输入有效的节点地址、别名、端口和 Linux 平台")
		return
	}
	if !claimHostName(node.Name) {
		bundleFailure(ctx, http.StatusConflict, "该节点地址已有正在执行的保存请求，请稍后重试")
		return
	}
	defer releaseHostName(node.Name)
	secret, builder, ok := standaloneBuildConfig(ctx)
	if !ok || !bundleNameAvailable(ctx, node) || !claimStandaloneBuild(ctx) {
		return
	}
	defer func() { <-bundleBuildSlot }()
	credentials, err := prepareBundleTLS(time.Now(), node.Name)
	if err != nil {
		standaloneTLSFailure(ctx)
		return
	}
	defer clear(credentials.keyPEM)
	var key [32]byte
	defer clear(key[:])
	if _, err := rand.Read(key[:]); err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点密钥生成失败")
		return
	}
	requestCtx := ctx.Req.Request.Context()
	if requestCtx.Err() != nil {
		return
	}
	node.StandalonePlatform = platform
	node.NodeCertFingerprint = leafFingerprint(credentials.certPEM)
	if node.NodeCertFingerprint == "" {
		standaloneTLSFailure(ctx)
		return
	}
	var program []byte
	defer func() { clear(program) }()
	var stored *models.HostProgram
	var cleanup func()
	completed := false
	defer func() {
		if !completed && cleanup != nil {
			cleanup()
		}
	}()
	err = node.CreateWithPreparedNodeKeyWithSession(secret, key, func(id int16, session *xorm.Session) error {
		program, err = buildStandaloneProgram(requestCtx, builder, platform, id, node.Port, key, credentials)
		if err != nil {
			return err
		}
		stored, cleanup, err = storeNodeProgram(session, id, 0, "standalone", platform,
			fmt.Sprintf("gocron-node-%d-%s", id, platform), program, secret)
		if err != nil {
			return err
		}
		return requestCtx.Err()
	})
	if err != nil {
		standaloneFailure(ctx, err)
		return
	}
	completed = true
	logProgramSaved(stored)
	ctx.Data[bundleCreatedKey] = int64(node.Id)
	writeStandaloneDownload(ctx, node.Id, platform, program)
}

// ReplaceStandalone never stages an online rotation. Compiling and validating
// the new executable precedes the guarded credential update and download.
func ReplaceStandalone(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	id, err := strconv.ParseInt(ctx.Params(":id"), 10, 16)
	if err != nil || id <= 0 {
		bundleFailure(ctx, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	secret, builder, ok := standaloneBuildConfig(ctx)
	if !ok || !claimStandaloneBuild(ctx) {
		return
	}
	defer func() { <-bundleBuildSlot }()
	if err := ctx.Req.ParseForm(); err != nil {
		bundleFailure(ctx, http.StatusBadRequest, "无效的替换参数")
		return
	}
	minutes, supplied := ctx.Req.PostForm["grace_minutes"]
	if supplied && (len(minutes) != 1 || (minutes[0] != "60" && minutes[0] != "0")) {
		bundleFailure(ctx, http.StatusBadRequest, "过渡期仅支持 60 分钟或立即失效")
		return
	}
	immediate := supplied && minutes[0] == "0"
	state, err := models.GetStandaloneHost(int(id))
	if err != nil {
		standaloneFailure(ctx, err)
		return
	}
	address, port, platform := state.Endpoint()
	credentials, err := prepareBundleTLS(time.Now(), address)
	if err != nil {
		standaloneTLSFailure(ctx)
		return
	}
	defer clear(credentials.keyPEM)
	var key [32]byte
	defer clear(key[:])
	if _, err := rand.Read(key[:]); err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点密钥生成失败")
		return
	}
	requestCtx := ctx.Req.Request.Context()
	var program []byte
	defer func() { clear(program) }()
	var stored *models.HostProgram
	var cleanup func()
	completed := false
	defer func() {
		if !completed && cleanup != nil {
			cleanup()
		}
	}()
	err = state.ReplaceNodeKeyWithGraceAndProgram(requestCtx, secret, key, leafFingerprint(credentials.certPEM), immediate, func() error {
		program, err = buildStandaloneProgram(requestCtx, builder, platform, int16(id), port, key, credentials)
		return err
	}, func(session *xorm.Session, generation int64) error {
		stored, cleanup, err = storeNodeProgram(session, int16(id), generation, "standalone", platform,
			fmt.Sprintf("gocron-node-%d-%s", id, platform), program, secret)
		return err
	})
	if err != nil {
		standaloneFailure(ctx, err)
		return
	}
	completed = true
	logProgramSaved(stored)
	writeStandaloneDownload(ctx, int16(id), platform, program)
}

// RegenerateProgram converts an ordinary node to a downloaded
// single-file program with an optional grace period for its previous key.
func RegenerateProgram(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	id, err := strconv.ParseInt(ctx.Params(":id"), 10, 16)
	if err != nil || id <= 0 {
		bundleFailure(ctx, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	secret, builder, ok := standaloneBuildConfig(ctx)
	if !ok || !claimStandaloneBuild(ctx) {
		return
	}
	defer func() { <-bundleBuildSlot }()
	ctx.Req.Request.Body = http.MaxBytesReader(ctx.Resp, ctx.Req.Request.Body, 8<<10)
	if err := ctx.Req.ParseForm(); err != nil {
		bundleFailure(ctx, http.StatusBadRequest, "无效的节点参数")
		return
	}
	platform := ctx.Req.PostForm.Get("platform")
	if bundleMachine(platform) == elf.EM_NONE {
		bundleFailure(ctx, http.StatusBadRequest, "请选择有效的 Linux 平台")
		return
	}
	minutes, supplied := ctx.Req.PostForm["grace_minutes"]
	if supplied && (len(minutes) != 1 || (minutes[0] != "60" && minutes[0] != "0")) {
		bundleFailure(ctx, http.StatusBadRequest, "过渡期仅支持 60 分钟或立即失效")
		return
	}
	immediate := supplied && minutes[0] == "0"
	state, err := models.GetRegeneratableHost(int(id))
	if err != nil {
		standaloneFailure(ctx, err)
		return
	}
	address, port := state.Endpoint()
	if !validBundleTarget(address) || port < 1 || port > 65535 {
		bundleFailure(ctx, http.StatusBadRequest, "请先修改节点，填写有效的主机名和端口")
		return
	}
	credentials, err := prepareBundleTLS(time.Now(), address)
	if err != nil {
		standaloneTLSFailure(ctx)
		return
	}
	defer clear(credentials.keyPEM)
	var key [32]byte
	defer clear(key[:])
	if _, err := rand.Read(key[:]); err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点密钥生成失败")
		return
	}
	requestCtx := ctx.Req.Request.Context()
	var program []byte
	defer func() { clear(program) }()
	var stored *models.HostProgram
	var cleanup func()
	completed := false
	defer func() {
		if !completed && cleanup != nil {
			cleanup()
		}
	}()
	err = state.RegenerateProgramWithGraceAndProgram(requestCtx, secret, key, leafFingerprint(credentials.certPEM), platform, immediate, func() error {
		program, err = buildStandaloneProgram(requestCtx, builder, platform, int16(id), port, key, credentials)
		return err
	}, func(session *xorm.Session, generation int64) error {
		stored, cleanup, err = storeNodeProgram(session, int16(id), generation, "standalone", platform,
			fmt.Sprintf("gocron-node-%d-%s", id, platform), program, secret)
		return err
	})
	if err != nil {
		standaloneFailure(ctx, err)
		return
	}
	completed = true
	logProgramSaved(stored)
	writeStandaloneDownload(ctx, int16(id), platform, program)
}

func leafFingerprint(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(block.Bytes))
}

func EndGrace(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	if err := ctx.Req.ParseForm(); err != nil {
		bundleFailure(ctx, http.StatusBadRequest, "无效的过渡期参数")
		return
	}
	generation, err := strconv.ParseInt(ctx.Req.PostForm.Get("generation"), 10, 64)
	id := ctx.ParamsInt(":id")
	if err != nil || generation <= 0 || id < 1 || id > 32767 {
		bundleFailure(ctx, http.StatusBadRequest, "请刷新列表后重试")
		return
	}
	if err := models.EndStandaloneGrace(id, generation); err != nil {
		standaloneFailure(ctx, err)
		return
	}
	ctx.Resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	ctx.Resp.Write([]byte(`{"code":0,"message":"已结束过渡期","data":null}`))
}

func authorizeStandaloneDownload(ctx *macaron.Context) bool {
	noStoreNodeKeyResponse(ctx)
	ctx.Resp.Header().Set("X-Content-Type-Options", "nosniff")
	if !user.IsLogin(ctx) || !user.IsAdmin(ctx) {
		bundleFailure(ctx, http.StatusForbidden, "您无权限访问")
		return false
	}
	return true
}

func standaloneBuildConfig(ctx *macaron.Context) (string, string, bool) {
	secret, builder := nodeKeyStorageSecret(), os.Getenv("GOCRON_NODE_BUNDLE_BUILDER")
	if strings.TrimSpace(secret) == "" {
		bundleFailure(ctx, http.StatusServiceUnavailable, "请先在调度端配置持久化 auth_secret")
		return "", "", false
	}
	if !filepath.IsAbs(builder) {
		bundleFailure(ctx, http.StatusServiceUnavailable, "调度端尚未配置节点编译器")
		return "", "", false
	}
	return secret, builder, true
}

func claimStandaloneBuild(ctx *macaron.Context) bool {
	select {
	case bundleBuildSlot <- struct{}{}:
		return true
	default:
		bundleFailure(ctx, http.StatusServiceUnavailable, "正在生成其他节点的程序，请稍后重试")
		return false
	}
}

func standaloneTLSFailure(ctx *macaron.Context) {
	bundleFailure(ctx, http.StatusServiceUnavailable, "节点 TLS 证书无法签发，请检查调度端双向 TLS、节点签发 CA 和客户端信任 CA 配置")
}

func standaloneFailure(ctx *macaron.Context, err error) {
	if ctx.Req.Request.Context().Err() != nil {
		return
	}
	switch {
	case errors.Is(err, errStandaloneBuild):
		bundleFailure(ctx, http.StatusServiceUnavailable, "节点编译失败，请检查调度端编译器配置或稍后重试")
	case errors.Is(err, models.ErrHostNodeNotFound):
		bundleFailure(ctx, http.StatusNotFound, "主机不存在")
	case errors.Is(err, models.ErrNotStandaloneHost):
		bundleFailure(ctx, http.StatusConflict, "仅独立节点支持替换并下载程序")
	case errors.Is(err, models.ErrProgramAlreadyStandalone):
		bundleFailure(ctx, http.StatusConflict, "该节点已转为单文件节点，请刷新列表后重试")
	case errors.Is(err, models.ErrStandaloneGraceActive):
		bundleFailure(ctx, http.StatusConflict, "正在过渡中，请先结束过渡期或选择立即失效")
	case errors.Is(err, models.ErrHostNodeKeyRotationConflict):
		bundleFailure(ctx, http.StatusConflict, "节点状态已变化，或旧轮换仍未完成。请刷新；待轮换节点须选择立即失效。")
	default:
		bundleFailure(ctx, http.StatusInternalServerError, "无法保存独立节点身份")
	}
}

func writeStandaloneDownload(ctx *macaron.Context, id int16, platform string, program []byte) {
	name := fmt.Sprintf("gocron-node-%d-%s", id, platform)
	ctx.Resp.Header().Set("Content-Type", "application/octet-stream")
	ctx.Resp.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	ctx.Resp.Header().Set("Content-Length", strconv.Itoa(len(program)))
	ctx.Resp.Write(program)
}

func buildStandaloneProgram(requestCtx context.Context, builder, platform string, id int16, port int, key [32]byte, tls bundleTLS) ([]byte, error) {
	defer clear(key[:])
	if bundleMachine(platform) == elf.EM_NONE || requestCtx.Err() != nil {
		return nil, errStandaloneBuild
	}
	input, err := standaloneBuildInput(id, port, key, tls)
	if err != nil {
		return nil, errStandaloneBuild
	}
	defer clear(input)
	// Match the ZIP builder cleanup guarantee on client disconnect. The
	// command is separately time-bounded; the disconnected request cannot commit.
	program, err := runNodeBuilder(context.WithoutCancel(requestCtx), builder, platform, input)
	if err != nil {
		return nil, errStandaloneBuild
	}
	return program, nil
}

const maxStandaloneBuildInput = 256 << 10

func standaloneBuildInput(id int16, port int, key [32]byte, tls bundleTLS) ([]byte, error) {
	defer clear(key[:])
	if id <= 0 || port <= 0 || port > 65535 || len(tls.certPEM) == 0 || len(tls.keyPEM) == 0 || len(tls.clientCAPEM) == 0 ||
		len(tls.certPEM)+len(tls.keyPEM)+len(tls.clientCAPEM) > maxStandaloneBuildInput {
		return nil, errStandaloneBuild
	}
	input, err := json.Marshal(struct {
		ID          int16  `json:"id"`
		Port        int    `json:"port"`
		Key         string `json:"key"`
		CertPEM     string `json:"cert_pem"`
		KeyPEM      string `json:"key_pem"`
		ClientCAPEM string `json:"client_ca_pem"`
	}{id, port, base64.RawURLEncoding.EncodeToString(key[:]), string(tls.certPEM), string(tls.keyPEM), string(tls.clientCAPEM)})
	if err != nil || len(input) > maxStandaloneBuildInput {
		clear(input)
		return nil, errStandaloneBuild
	}
	return input, nil
}
