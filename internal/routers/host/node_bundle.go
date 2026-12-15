package host

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"debug/elf"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/routers/base"
	"github.com/ouqiang/gocron/internal/routers/user"
	"gopkg.in/macaron.v1"
)

const bundleMaxExecutable = 32 << 20

var bundleBuildSlot = make(chan struct{}, 1)

const bundleCreatedKey = "host.nodeBundle.createdID"

// CreatedBundleID returns the committed ID for the audit middleware.
func CreatedBundleID(ctx *macaron.Context) int64 {
	id, _ := ctx.Data[bundleCreatedKey].(int64)
	return id
}

// CreateBundle creates a Linux node and returns its credentials exactly once.
func CreateBundle(ctx *macaron.Context) {
	noStoreNodeKeyResponse(ctx)
	ctx.Resp.Header().Set("X-Content-Type-Options", "nosniff")
	if !user.IsLogin(ctx) || !user.IsAdmin(ctx) {
		bundleFailure(ctx, http.StatusForbidden, "您无权限访问")
		return
	}
	node, platform, err := readBundleForm(ctx)
	if err != nil {
		bundleFailure(ctx, http.StatusBadRequest, "请输入有效的节点地址、别名、端口和 Linux 平台")
		return
	}
	secret := nodeKeyStorageSecret()
	if strings.TrimSpace(secret) == "" {
		bundleFailure(ctx, http.StatusServiceUnavailable, "请先在调度端配置持久化 auth_secret")
		return
	}
	builder := os.Getenv("GOCRON_NODE_BUNDLE_BUILDER")
	if !filepath.IsAbs(builder) {
		bundleFailure(ctx, http.StatusServiceUnavailable, "调度端尚未配置节点编译器")
		return
	}
	if !claimHostName(node.Name) {
		bundleFailure(ctx, http.StatusConflict, "该节点地址已有正在执行的保存请求，请稍后重试")
		return
	}
	defer releaseHostName(node.Name)
	if !bundleNameAvailable(ctx, node) {
		return
	}
	select {
	case bundleBuildSlot <- struct{}{}:
		defer func() { <-bundleBuildSlot }()
	default:
		bundleFailure(ctx, http.StatusServiceUnavailable, "正在生成其他节点的安装包，请稍后重试")
		return
	}
	credentials, err := prepareBundleTLS(time.Now(), node.Name)
	if err != nil {
		bundleFailure(ctx, http.StatusServiceUnavailable, "节点 TLS 证书无法签发，请检查调度端双向 TLS、节点签发 CA 和客户端信任 CA 配置")
		return
	}
	defer clear(credentials.keyPEM)
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点密钥生成失败")
		return
	}
	defer clear(key[:])
	requestCtx := ctx.Req.Request.Context()
	// Let the bounded helper clean its private workspace even if the client
	// disconnects. A disconnected request still cannot proceed to creation.
	executable, err := buildBundleExecutable(context.WithoutCancel(requestCtx), builder, platform, key)
	if err != nil {
		bundleFailure(ctx, http.StatusServiceUnavailable, "节点编译失败，请检查调度端编译器配置或稍后重试")
		return
	}
	defer clear(executable)
	if requestCtx.Err() != nil {
		return
	}
	var archive []byte
	defer func() { clear(archive) }()
	var stored *models.HostProgram
	var cleanup func()
	completed := false
	defer func() {
		if !completed && cleanup != nil {
			cleanup()
		}
	}()
	// Do not hold the scheduler's mutation lock during compilation. Repeat the
	// uniqueness check inside it because another request may have created the node.
	base.ScheduleMutation.Lock()
	if !bundleNameAvailable(ctx, node) {
		base.ScheduleMutation.Unlock()
		return
	}
	err = node.CreateWithPreparedNodeKeyWithSession(secret, key, func(id int16, session *xorm.Session) error {
		if err := requestCtx.Err(); err != nil {
			return err
		}
		archive, err = makeBundleZIP(id, node.Port, node.Name, executable, credentials)
		if err != nil {
			return err
		}
		stored, cleanup, err = storeNodeProgram(session, id, 0, "zip", platform,
			fmt.Sprintf("gocron-node-%d-%s.zip", id, platform), archive, secret)
		if err != nil {
			return err
		}
		return requestCtx.Err()
	})
	base.ScheduleMutation.Unlock()
	if err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点或安装包创建失败")
		return
	}
	completed = true
	logProgramSaved(stored)
	ctx.Data[bundleCreatedKey] = int64(node.Id)
	name := fmt.Sprintf("gocron-node-%d-%s.zip", node.Id, platform)
	ctx.Resp.Header().Set("Content-Type", "application/zip")
	ctx.Resp.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	ctx.Resp.Header().Set("Content-Length", strconv.Itoa(len(archive)))
	ctx.Resp.Write(archive)
}

func bundleFailure(ctx *macaron.Context, status int, message string) {
	json := utils.JsonResponse{}
	ctx.Resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	ctx.Resp.WriteHeader(status)
	ctx.Resp.Write([]byte(json.Failure(status, message)))
}

func bundleNameAvailable(ctx *macaron.Context, node *models.Host) bool {
	exists, err := node.NameExists(node.Name, 0)
	if err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "无法检查节点地址")
		return false
	}
	if exists {
		bundleFailure(ctx, http.StatusConflict, "主机名已存在")
		return false
	}
	return true
}

func readBundleForm(ctx *macaron.Context) (*models.Host, string, error) {
	r := ctx.Req.Request
	r.Body = http.MaxBytesReader(ctx.Resp, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		return nil, "", err
	}
	if id := r.PostForm.Get("id"); id != "" && id != "0" {
		return nil, "", errors.New("bundle only creates new nodes")
	}
	platform := r.PostForm.Get("platform")
	port, err := strconv.Atoi(r.PostForm.Get("port"))
	name := strings.TrimSpace(r.PostForm.Get("name"))
	alias := strings.TrimSpace(r.PostForm.Get("alias"))
	remark := strings.TrimSpace(r.PostForm.Get("remark"))
	if bundleMachine(platform) == elf.EM_NONE || err != nil || port < 1 || port > 65535 ||
		!validBundleTarget(name) || alias == "" || !utf8.ValidString(alias) || utf8.RuneCountInString(alias) > 32 ||
		!utf8.ValidString(remark) || utf8.RuneCountInString(remark) > 100 {
		return nil, "", errors.New("invalid node bundle form")
	}
	return &models.Host{Name: name, Alias: alias, Port: port, Remark: remark}, platform, nil
}

func validBundleTarget(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	if ip := net.ParseIP(name); ip != nil {
		return !ip.IsUnspecified() && !ip.IsMulticast()
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			c := label[i]
			if c != '-' && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}

func bundleMachine(platform string) elf.Machine {
	switch platform {
	case "linux-amd64":
		return elf.EM_X86_64
	case "linux-arm64":
		return elf.EM_AARCH64
	default:
		return elf.EM_NONE
	}
}

type bundleExecutableBuffer struct{ buffer bytes.Buffer }

func (b *bundleExecutableBuffer) Write(p []byte) (int, error) {
	if len(p) > bundleMaxExecutable-b.buffer.Len() {
		return 0, errors.New("node executable exceeds size limit")
	}
	return b.buffer.Write(p)
}

func buildBundleExecutable(parent context.Context, builder, platform string, key [32]byte) ([]byte, error) {
	defer clear(key[:])
	encoded := make([]byte, base64.RawURLEncoding.EncodedLen(len(key))+1)
	base64.RawURLEncoding.Encode(encoded, key[:])
	encoded[len(encoded)-1] = '\n'
	defer clear(encoded)
	return runNodeBuilder(parent, builder, platform, encoded)
}

func runNodeBuilder(parent context.Context, builder, platform string, input []byte) ([]byte, error) {
	wantMachine := bundleMachine(platform)
	if wantMachine == elf.EM_NONE || !filepath.IsAbs(builder) {
		return nil, errors.New("invalid builder or platform")
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, builder, platform)
	cmd.Stdin = bytes.NewReader(input)
	cmd.WaitDelay = 2 * time.Second
	var output bundleExecutableBuffer
	cmd.Stdout = &output
	// Compiler diagnostics may quote generated source; never log or reflect them.
	if err := cmd.Run(); err != nil {
		clear(output.buffer.Bytes())
		return nil, errors.New("node builder failed")
	}
	binary, err := elf.NewFile(bytes.NewReader(output.buffer.Bytes()))
	if err != nil || binary.Machine != wantMachine || binary.Class != elf.ELFCLASS64 || binary.Type != elf.ET_EXEC {
		clear(output.buffer.Bytes())
		return nil, errors.New("unexpected node executable format")
	}
	return output.buffer.Bytes(), nil
}

func makeBundleZIP(id int16, port int, address string, executable []byte, tls bundleTLS) ([]byte, error) {
	listenIP := "0.0.0.0"
	if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
		listenIP = "::"
	}
	launcher := fmt.Sprintf(`#!/bin/sh
set -eu
umask 077
cd -- "$(dirname -- "$0")"
root=$(pwd -P)
unset GOCRON_NODE_ID GOCRON_NODE_KEY_FILE
export GOCRON_NODE_ID_FILE="$root/node-id"
export GOCRON_NODE_ROTATION_STATE_FILE="$root/rotation/node-key.state"
mkdir -p "$root/rotation"
chmod 700 "$root/rotation"
chmod 600 "$root/node-id" "$root/node.key"
chmod 700 "$root/gocron-node"
exec "$root/gocron-node" -s '%s' -enable-tls -ca-file "$root/scheduler-ca.pem" -cert-file "$root/node.crt" -key-file "$root/node.key"
`, net.JoinHostPort(listenIP, strconv.Itoa(port)))
	readme := fmt.Sprintf(`GoCron node %d (%s:%d)

This archive and executable contain this node's credentials. Keep both private;
do not share them. The embedded initial command key is not encrypted.
Unpack as the dedicated non-root node user in an owner-only persistent directory
(mode 0700). Run: chmod 700 start.sh && ./start.sh
Project and dependency licenses: ./gocron-node --licenses
Allow scheduler connections to the configured port; restrict other access.
Keep the rotation/ directory after deployment. Do not restore older state or
reuse this package on another node. The TLS certificate expires on %s.
`, id, address, port, tls.expires.UTC().Format(time.RFC3339))
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for _, file := range []struct {
		name string
		mode os.FileMode
		data []byte
	}{
		{"gocron-node", 0o700, executable},
		{"node-id", 0o600, []byte(fmt.Sprintf("%d\n", id))},
		{"start.sh", 0o700, []byte(launcher)},
		{"node.crt", 0o600, tls.certPEM},
		{"node.key", 0o600, tls.keyPEM},
		{"scheduler-ca.pem", 0o600, tls.clientCAPEM},
		{"README.txt", 0o600, []byte(readme)},
	} {
		// Store instead of compressing credentials beside the large executable;
		// the executable copy is bounded and avoids long work under the DB lock.
		h := &zip.FileHeader{Name: file.name, Method: zip.Store}
		h.SetMode(file.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(file.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}
