package host

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-macaron/binding"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/rpc/client"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	"github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/routers/base"
	"github.com/ouqiang/gocron/internal/routers/user"
	"github.com/ouqiang/gocron/internal/service"
	macaron "gopkg.in/macaron.v1"
)

const testConnectionCommand = "echo hello"
const testConnectionTimeout = 5

// Index 主机列表
func Index(ctx *macaron.Context) string {
	hostModel := new(models.Host)
	queryParams := parseQueryParams(ctx)
	total, err := hostModel.Total(queryParams)
	if err != nil {
		return base.ListFailure("host", err)
	}
	hosts, err := hostModel.List(queryParams)
	if err != nil {
		return base.ListFailure("host", err)
	}

	jsonResp := utils.JsonResponse{}

	return jsonResp.Success(utils.SuccessContent, map[string]interface{}{
		"total":       total,
		"data":        hosts,
		"server_unix": time.Now().Unix(),
	})
}

// All 获取所有主机
func All(ctx *macaron.Context) string {
	hostModel := new(models.Host)
	hostModel.PageSize = -1
	hosts, err := hostModel.List(models.CommonMap{})
	if err != nil {
		return base.ListFailure("host", err)
	}

	jsonResp := utils.JsonResponse{}

	return jsonResp.Success(utils.SuccessContent, hosts)
}

// Detail 主机详情
func Detail(ctx *macaron.Context) string {
	hostModel := new(models.Host)
	id := ctx.ParamsInt(":id")
	err := hostModel.Find(id)
	jsonResp := utils.JsonResponse{}
	if err != nil || hostModel.Id == 0 {
		logger.Errorf("获取主机详情失败#主机id-%d", id)
		return jsonResp.Success(utils.SuccessContent, nil)
	}

	return jsonResp.Success(utils.SuccessContent, hostModel)
}

type HostForm struct {
	Id     int16
	Name   string `binding:"Required;MaxSize(64)"`
	Alias  string `binding:"Required;MaxSize(32)"`
	Port   int    `binding:"Required;Range(1-65535)"`
	Remark string
}

// Error 表单验证错误处理
func (f HostForm) Error(ctx *macaron.Context, errs binding.Errors) {
	if len(errs) == 0 {
		return
	}
	json := utils.JsonResponse{}
	content := json.CommonFailure("表单验证失败, 请检测输入")
	ctx.Write([]byte(content))
}

// Store 保存、修改主机信息
func Store(ctx *macaron.Context, form HostForm) string {
	json := utils.JsonResponse{}
	if form.Id == 0 {
		noStoreNodeKeyResponse(ctx)
	}
	if !user.IsLogin(ctx) || !user.IsAdmin(ctx) {
		return json.Failure(utils.UnauthorizedError, "您无权限访问")
	}
	base.ScheduleMutation.Lock()
	defer base.ScheduleMutation.Unlock()
	hostModel := new(models.Host)
	id := form.Id
	if id < 0 {
		return json.CommonFailure("参数错误")
	}
	name := strings.TrimSpace(form.Name)
	if !claimHostName(name) {
		return json.CommonFailure("该节点地址已有正在执行的保存请求，请稍后重试")
	}
	defer releaseHostName(name)
	nameExist, err := hostModel.NameExists(name, id)
	if err != nil {
		return json.CommonFailure("操作失败", err)
	}
	if nameExist {
		return json.CommonFailure("主机名已存在")
	}

	hostModel.Name = name
	hostModel.Alias = strings.TrimSpace(form.Alias)
	hostModel.Port = form.Port
	hostModel.Remark = strings.TrimSpace(form.Remark)
	if id == 0 {
		key, err := hostModel.CreateWithNodeKey(nodeKeyStorageSecret())
		if err != nil {
			return nodeKeyOperationFailure(err)
		}
		return json.Success("已创建节点并签发密钥", nodeKeyIssue{ID: int(hostModel.Id), Key: key})
	}

	oldHostModel := new(models.Host)
	err = oldHostModel.Find(int(id))
	if err != nil || oldHostModel.Id == 0 {
		return json.CommonFailure("主机不存在")
	}

	_, err = hostModel.UpdateBean(id)
	if err != nil {
		if errors.Is(err, models.ErrStandaloneIdentityRequired) {
			return json.CommonFailure("独立节点的地址和端口不可修改；请创建新节点")
		}
		if errors.Is(err, models.ErrHostNodeKeyRotationConflict) {
			return json.CommonFailure("请先完成节点密钥轮换，再修改节点地址或端口")
		}
		return json.CommonFailure("保存失败", err)
	}

	if oldHostModel.Name != hostModel.Name || oldHostModel.Port != hostModel.Port {
		grpcpool.Pool.ReleaseEndpoint(oldHostModel.Name, oldHostModel.Port)
	}

	taskModel := new(models.Task)
	tasks, err := taskModel.ActiveListByHostId(id)
	if err != nil {
		return json.CommonFailure("刷新任务主机信息失败", err)
	}
	service.ServiceTask.BatchAdd(tasks)
	return json.Success("保存成功", nil)
}

type nodeKeyIssue struct {
	ID  int    `json:"id"`
	Key string `json:"node_key"`
}

var activeNodeRotations sync.Map // node ID -> in-flight HTTP request

// RotateKey also provisions a legacy node that has not yet received a key.
func RotateKey(ctx *macaron.Context) string {
	noStoreNodeKeyResponse(ctx)
	json := utils.JsonResponse{}
	if !user.IsLogin(ctx) || !user.IsAdmin(ctx) {
		return json.Failure(utils.UnauthorizedError, "您无权限访问")
	}
	id := ctx.ParamsInt(":id")
	if id < 1 || id > 32767 {
		return json.CommonFailure("无效的节点 ID")
	}
	if _, busy := activeNodeRotations.LoadOrStore(id, struct{}{}); busy {
		return json.CommonFailure("该节点正在轮换密钥，请稍后刷新")
	}
	defer activeNodeRotations.Delete(id)
	base.ScheduleMutation.Lock()
	state, err := models.BeginHostNodeKeyRotation(id, nodeKeyStorageSecret())
	if errors.Is(err, models.ErrHostNodeKeyUnprovisioned) {
		key, err := models.ProvisionHostNodeKey(id, nodeKeyStorageSecret())
		base.ScheduleMutation.Unlock()
		if err != nil {
			return nodeKeyOperationFailure(err)
		}
		return json.Success("已签发初始节点密钥", nodeKeyIssue{ID: id, Key: key})
	}
	base.ScheduleMutation.Unlock()
	if err != nil {
		return nodeKeyOperationFailure(err)
	}
	defer clear(state.ActiveKey)
	defer clear(state.NextKey)
	requestCtx, cancel := context.WithTimeout(ctx.Req.Request.Context(), 8*time.Second)
	defer cancel()
	next := base64.RawURLEncoding.EncodeToString(state.NextKey)
	node := state.Host
	if !state.Promoted {
		current := base64.RawURLEncoding.EncodeToString(state.ActiveKey)
		if err := client.PrepareNodeKey(requestCtx, node.Name, node.Port, int64(node.Id), int64(state.Generation), current, next); err != nil {
			return json.CommonFailure("节点未确认准备，轮换已保留。请确认节点在线且支持在线轮换，然后重试。")
		}
		if err := state.Promote(); err != nil {
			return json.CommonFailure("轮换暂未确认，请重试。")
		}
	}
	if err := client.CommitNodeKey(requestCtx, node.Name, node.Port, int64(node.Id), int64(state.Generation), next); err != nil {
		return json.CommonFailure("节点暂未确认轮换完成，请重试以继续。")
	}
	if err := state.Finish(); err != nil {
		return json.CommonFailure("轮换结果暂未登记，请重试确认。")
	}
	return json.Success("节点密钥已在线轮换", nil)
}

func nodeKeyStorageSecret() string {
	if app.Setting == nil {
		return ""
	}
	return app.Setting.NodeKeyStorageSecret
}

func noStoreNodeKeyResponse(ctx *macaron.Context) {
	ctx.Resp.Header().Set("Cache-Control", "no-store")
	ctx.Resp.Header().Set("Pragma", "no-cache")
}

func nodeKeyOperationFailure(err error) string {
	json := utils.JsonResponse{}
	switch {
	case errors.Is(err, models.ErrHostNodeNotFound):
		return json.CommonFailure("主机不存在")
	case errors.Is(err, models.ErrNodeKeyStorageUnavailable):
		return json.CommonFailure("请先在调度端配置持久化 auth_secret")
	case errors.Is(err, models.ErrStandaloneIdentityRequired):
		return json.CommonFailure("独立节点不支持在线轮换，请生成并下载新程序")
	case errors.Is(err, models.ErrHostNodeKeyRotationConflict):
		return json.CommonFailure("节点密钥状态已变化，请刷新后重试")
	default:
		// Do not log SQL/driver errors: they may include data from the write.
		return json.CommonFailure("节点密钥签发失败")
	}
}

// Remove 删除主机
func Remove(ctx *macaron.Context) string {
	base.ScheduleMutation.Lock()
	defer base.ScheduleMutation.Unlock()
	id, err := strconv.Atoi(ctx.Params(":id"))
	json := utils.JsonResponse{}
	if err != nil || id < 1 || id > 32767 {
		return json.CommonFailure("参数错误", err)
	}
	taskHostModel := new(models.TaskHost)
	exist, err := taskHostModel.HostIdExist(int16(id))
	if err != nil {
		return json.CommonFailure("操作失败", err)
	}
	if exist {
		return json.CommonFailure("有任务引用此主机，不能删除")
	}

	hostModel := new(models.Host)
	err = hostModel.Find(int(id))
	if err != nil {
		return json.CommonFailure("主机不存在")
	}

	_, err = hostModel.Delete(id)
	if err != nil {
		return json.CommonFailure("操作失败", err)
	}
	if root := nodeProgramRoot(); root != "" {
		if err := os.RemoveAll(filepath.Join(root, strconv.Itoa(id))); err != nil {
			logger.Warnf("删除节点程序文件失败#节点ID-%d", id)
		}
	}

	grpcpool.Pool.ReleaseEndpoint(hostModel.Name, hostModel.Port)

	return json.Success("操作成功", nil)
}

// Ping 测试主机是否可连接
func Ping(ctx *macaron.Context) string {
	json := utils.JsonResponse{}
	if !user.IsLogin(ctx) || !user.IsAdmin(ctx) {
		return json.Failure(utils.UnauthorizedError, "您无权限访问")
	}
	hostModel, key, err := models.LookupHostNodeTarget(ctx.ParamsInt(":id"), nodeKeyStorageSecret())
	if err != nil {
		switch {
		case errors.Is(err, models.ErrHostNodeNotFound):
			return json.CommonFailure("主机不存在")
		case errors.Is(err, models.ErrHostNodeKeyUnprovisioned):
			return json.CommonFailure("请先签发并配置节点密钥")
		default:
			return json.CommonFailure("无法读取节点密钥")
		}
	}
	defer clear(key)
	taskReq := &rpc.TaskRequest{Id: time.Now().UnixNano(), Command: testConnectionCommand, Timeout: testConnectionTimeout}
	if _, err := service.DispatchNodeCommand(ctx.Req.Request.Context(), hostModel, key, taskReq); err != nil {
		// Never reflect a remote process's output or RPC error into the console.
		return json.CommonFailure("连接失败，请检查节点地址、TLS 和节点密钥配置")
	}

	return json.Success("连接成功", nil)
}

// 解析查询参数
func parseQueryParams(ctx *macaron.Context) models.CommonMap {
	var params = models.CommonMap{}
	params["Id"] = ctx.QueryInt("id")
	params["Name"] = ctx.QueryTrim("name")
	base.ParsePageAndPageSize(ctx, params)

	return params
}
