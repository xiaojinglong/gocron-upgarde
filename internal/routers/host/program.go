package host

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"gopkg.in/macaron.v1"
)

var errProgramStorage = errors.New("cannot persist node program")

func nodeProgramRoot() string {
	if dir := strings.TrimSpace(os.Getenv("GOCRON_NODE_PROGRAM_DIR")); dir != "" {
		if filepath.IsAbs(dir) {
			return dir
		}
		return ""
	}
	if filepath.IsAbs(app.ConfDir) {
		return filepath.Join(app.ConfDir, "node-programs")
	}
	return ""
}

func nodeProgramPath(program *models.HostProgram) (string, error) {
	if program == nil || program.HostId < 1 || !validProgramStorageName(program.StorageName) {
		return "", errProgramStorage
	}
	root := nodeProgramRoot()
	if root == "" {
		return "", errProgramStorage
	}
	return filepath.Join(root, strconv.Itoa(int(program.HostId)), program.StorageName), nil
}

func validProgramStorageName(name string) bool {
	if len(name) != 36 || !strings.HasSuffix(name, ".enc") {
		return false
	}
	for _, c := range name[:32] {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// storeNodeProgram writes the encrypted attachment and inserts its metadata in
// the caller's transaction. If the transaction later rolls back, the returned
// cleanup func removes the file again.
func storeNodeProgram(session *xorm.Session, hostID int16, generation int64, format, platform, filename string, payload []byte, secret string) (*models.HostProgram, func(), error) {
	if len(payload) == 0 || len(payload) > models.MaxHostProgramSize {
		return nil, nil, errProgramStorage
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, nil, err
	}
	storageName := hex.EncodeToString(random) + ".enc"
	digest := sha256.Sum256(payload)
	program := &models.HostProgram{
		HostId: hostID, Generation: generation, Format: format, Platform: platform,
		Filename: filename, Size: int64(len(payload)), Sha256: hex.EncodeToString(digest[:]),
		StorageName: storageName,
	}
	sealed, err := models.SealHostProgram(program, secret, payload)
	if err != nil {
		return nil, nil, errProgramStorage
	}
	defer clear(sealed)
	path, err := nodeProgramPath(program)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, nil, err
	}
	tmp, err := os.CreateTemp(dir, ".node-program-*")
	if err != nil {
		return nil, nil, err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return nil, nil, err
	}
	if _, err := tmp.Write(sealed); err != nil {
		return nil, nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return nil, nil, err
	}
	if _, err := session.Insert(program); err != nil {
		_ = os.Remove(path)
		return nil, nil, err
	}
	return program, func() { _ = os.Remove(path) }, nil
}

func loadNodeProgram(program *models.HostProgram, secret string) ([]byte, error) {
	path, err := nodeProgramPath(program)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 ||
		info.Size() > models.MaxHostProgramSize+1024 {
		return nil, errProgramStorage
	}
	sealed, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plain, err := models.OpenHostProgram(program, secret, sealed)
	if err != nil {
		clear(sealed)
		return nil, err
	}
	clear(sealed)
	return plain, nil
}

// NodePrograms lists generated programs for one node. Only metadata is
// returned; encrypted attachments are available through DownloadNodeProgram.
func NodePrograms(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	id, err := strconv.ParseInt(ctx.Params(":id"), 10, 16)
	if err != nil || id <= 0 {
		bundleFailure(ctx, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	var host models.Host
	if err := host.Find(int(id)); err != nil || host.Id == 0 {
		bundleFailure(ctx, http.StatusNotFound, "节点不存在")
		return
	}
	programs, err := models.ListHostPrograms(int16(id))
	if err != nil {
		bundleFailure(ctx, http.StatusInternalServerError, "节点程序记录加载失败")
		return
	}
	for i := range programs {
		programs[i].Current = programs[i].Generation == host.NodeKeyRotationGeneration
	}
	jsonResp := utils.JsonResponse{}
	ctx.Resp.Header().Set("Content-Type", "application/json; charset=utf-8")
	ctx.Resp.Write([]byte(jsonResp.Success(utils.SuccessContent, programs)))
}

func DownloadNodeProgram(ctx *macaron.Context) {
	if !authorizeStandaloneDownload(ctx) {
		return
	}
	id, err := strconv.ParseInt(ctx.Params(":id"), 10, 64)
	if err != nil || id <= 0 {
		bundleFailure(ctx, http.StatusBadRequest, "无效的节点程序 ID")
		return
	}
	program, err := models.FindHostProgram(id)
	if err != nil {
		bundleFailure(ctx, http.StatusNotFound, "节点程序不存在")
		return
	}
	ctx.Data["host_program_host_id"] = int64(program.HostId)
	secret := nodeKeyStorageSecret()
	if strings.TrimSpace(secret) == "" {
		bundleFailure(ctx, http.StatusServiceUnavailable, "请先在调度端配置持久化 auth_secret")
		return
	}
	payload, err := loadNodeProgram(program, secret)
	if err != nil {
		logger.Warnf("节点程序读取失败#节点ID-%d#程序ID-%d", program.HostId, program.ID)
		bundleFailure(ctx, http.StatusInternalServerError, "保存的节点程序无法读取，请重新生成")
		return
	}
	defer clear(payload)
	contentType := "application/octet-stream"
	if program.Format == "zip" {
		contentType = "application/zip"
	}
	ctx.Resp.Header().Set("Content-Type", contentType)
	ctx.Resp.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, program.Filename))
	ctx.Resp.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	logger.Infof("节点程序已再次下载#节点ID-%d#程序ID-%d", program.HostId, program.ID)
	ctx.Resp.Write(payload)
}

func logProgramSaved(program *models.HostProgram) {
	if program == nil {
		return
	}
	logger.Infof("节点程序已保存#节点ID-%d#程序ID-%d#格式-%s#平台-%s", program.HostId, program.ID, program.Format, program.Platform)
}
