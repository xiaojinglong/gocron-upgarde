package service

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ouqiang/goutil"

	"github.com/jakecoffman/cron"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/httpclient"
	"github.com/ouqiang/gocron/internal/modules/logger"
	rpcClient "github.com/ouqiang/gocron/internal/modules/rpc/client"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
)

var (
	ServiceTask Task
)

var (
	// 定时任务调度管理器
	schedulerMu  sync.Mutex
	serviceCron  *cron.Cron
	serviceQueue *schedulerQueue
	shutdownDone chan struct{}
	shellRuns    sync.Map // log ID → activeShellRun
)

// 任务ID作为Key
type Instance struct {
	m sync.Map
}

func (i *Instance) tryStart(key int) bool {
	_, running := i.m.LoadOrStore(key, struct{}{})
	return !running
}

func (i *Instance) done(key int) {
	i.m.Delete(key)
}

type Task struct{}

type TaskResult struct {
	Result     string
	Err        error
	RetryTimes int8
}

// startEpoch publishes a complete schedule snapshot only after it has loaded.
func (task Task) startEpoch(ctx context.Context, parallelism int, tasks []models.Task) error {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if serviceQueue != nil || shutdownDone != nil {
		return errors.New("preceding scheduler epoch has not drained")
	}
	parallelism = max(parallelism, 1)
	serviceQueue = newSchedulerQueueContext(ctx, parallelism, parallelism, executeScheduledRun)
	serviceCron = cron.New()
	for _, item := range tasks {
		addScheduleLocked(item)
	}
	serviceCron.Start()
	logger.Infof("定时任务初始化完成, 共%d个定时任务", len(tasks))
	return nil
}

// 批量添加任务
func (task Task) BatchAdd(tasks []models.Task) {
	for _, item := range tasks {
		task.RemoveAndAdd(item)
	}
}

// 删除任务后添加
func (task Task) RemoveAndAdd(taskModel models.Task) {
	task.Remove(taskModel.Id)
	task.Add(taskModel)
}

// 添加任务
func (task Task) Add(taskModel models.Task) {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	addScheduleLocked(taskModel)
}

func addScheduleLocked(taskModel models.Task) {
	if taskModel.Level == models.TaskLevelChild {
		logger.Errorf("添加任务失败#不允许添加子任务到调度器#任务Id-%d", taskModel.Id)
		return
	}
	handler := createHandler(taskModel)
	if handler == nil {
		logger.Error("创建任务处理Job失败,不支持的任务协议#", taskModel.Protocol)
		return
	}

	cronName := strconv.Itoa(taskModel.Id)
	q := serviceQueue
	if serviceCron == nil || q == nil || q.ctx.Err() != nil {
		return
	}
	err := goutil.PanicToError(func() {
		serviceCron.AddFunc(taskModel.Spec, func() {
			// A callback dispatched by old cron must never submit to a new epoch.
			if err := q.submit(taskModel, handler); err != nil {
				logger.Warnf("任务未进入调度队列#任务ID-%d#%v", taskModel.Id, err)
			}
		}, cronName)
	})
	if err != nil {
		logger.Error("添加任务到调度器失败#", err)
	}
}

func (task Task) NextRunTime(taskModel models.Task) time.Time {
	if taskModel.Level != models.TaskLevelParent ||
		taskModel.Status != models.Enabled {
		return time.Time{}
	}
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	if serviceCron == nil || serviceQueue.ctx.Err() != nil {
		return time.Time{}
	}
	entries := serviceCron.Entries()
	taskName := strconv.Itoa(taskModel.Id)
	for _, item := range entries {
		if item.Name == taskName {
			return item.Next
		}
	}

	return time.Time{}
}

type activeShellRun struct {
	taskID int
	cancel context.CancelFunc
}

func registerShellRun(parent context.Context, taskID int, runID int64) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	shellRuns.Store(runID, activeShellRun{taskID: taskID, cancel: cancel})
	return ctx, func() {
		shellRuns.Delete(runID)
		cancel()
	}
}

// Stop cancels the entire Shell run. The host arguments are retained for callers
// using the old per-node signature.
func (task Task) Stop(_ string, _ int, id int64) {
	if run, ok := shellRuns.Load(id); ok {
		run.(activeShellRun).cancel()
	}
}

// StopRun requests cancellation only if this log ID is an active Shell run for taskID.
func (task Task) StopRun(taskID int, runID int64) bool {
	value, ok := shellRuns.Load(runID)
	if !ok {
		return false
	}
	run := value.(activeShellRun)
	if run.taskID != taskID {
		return false
	}
	run.cancel()
	return true
}

func (task Task) Remove(id int) {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	if serviceCron != nil && shutdownDone == nil {
		serviceCron.RemoveJob(strconv.Itoa(id))
	}
}

// 等待所有任务结束后退出
func (task Task) WaitAndExit() {
	_ = task.Shutdown(context.Background())
}

// Shutdown stops admission, discards pending work, and cancels and waits for workers.
// A caller deadline bounds waiting, not the underlying cleanup.
func (task Task) Shutdown(ctx context.Context) error {
	schedulerMu.Lock()
	if serviceQueue == nil {
		schedulerMu.Unlock()
		return nil
	}
	if shutdownDone == nil {
		shutdownDone = make(chan struct{})
		done, q, c := shutdownDone, serviceQueue, serviceCron
		if q != nil {
			q.stop()
		}
		go func() {
			if c != nil {
				c.Stop()
			}
			if q != nil {
				<-q.done
			}
			schedulerMu.Lock()
			serviceCron, serviceQueue, shutdownDone = nil, nil, nil
			close(done)
			schedulerMu.Unlock()
		}()
	}
	done := shutdownDone
	schedulerMu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TryRun admits a task for future execution without waiting for queue space.
func (task Task) TryRun(taskModel models.Task) error {
	handler := createHandler(taskModel)
	if handler == nil {
		return errInvalidTaskProtocol
	}
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	if shutdownDone != nil {
		return errSchedulerStopping
	}
	if serviceQueue == nil {
		return errSchedulerUnavailable
	}
	return serviceQueue.submit(taskModel, handler)
}

func (task Task) Run(taskModel models.Task) {
	if err := task.TryRun(taskModel); err != nil {
		logger.Warnf("任务未进入调度队列#任务ID-%d#%v", taskModel.Id, err)
	}
}

type Handler interface {
	Run(taskModel models.Task, taskUniqueId int64) (string, error)
}

// HTTP任务
type HTTPHandler struct{}

// http任务执行时间不超过300秒
const HttpExecTimeout = 300

func (h *HTTPHandler) Run(taskModel models.Task, taskUniqueId int64) (result string, err error) {
	return h.run(context.Background(), taskModel, taskUniqueId)
}

func (h *HTTPHandler) run(ctx context.Context, taskModel models.Task, _ int64) (result string, err error) {
	if taskModel.Timeout <= 0 || taskModel.Timeout > HttpExecTimeout {
		taskModel.Timeout = HttpExecTimeout
	}
	var resp httpclient.ResponseWrapper
	if taskModel.HttpMethod == models.TaskHTTPMethodGet {
		resp = httpclient.GetContext(ctx, taskModel.Command, taskModel.Timeout)
	} else {
		url, params, _ := strings.Cut(taskModel.Command, "?")
		resp = httpclient.PostParamsContext(ctx, url, params, taskModel.Timeout)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return resp.Body, fmt.Errorf("HTTP请求未成功，状态码: %d", resp.StatusCode)
	}

	return resp.Body, err
}

// RPC调用执行任务
type RPCHandler struct {
	lookup func(int) (*models.Host, []byte, error)
}

func currentNode(id int) (*models.Host, []byte, error) {
	if app.Setting == nil {
		return nil, nil, errors.New("节点密钥配置尚未加载")
	}
	return models.LookupHostNodeTarget(id, app.Setting.NodeKeyStorageSecret)
}

func (h *RPCHandler) Run(taskModel models.Task, taskUniqueId int64) (result string, err error) {
	run := h.run(context.Background(), taskModel, taskUniqueId)
	return run.Result, run.Err
}

func (h *RPCHandler) run(ctx context.Context, taskModel models.Task, taskUniqueId int64) TaskResult {
	if len(taskModel.Hosts) == 0 {
		err := errors.New("Shell 任务没有配置执行节点")
		return TaskResult{Result: err.Error(), Err: err}
	}
	results := make([]TaskResult, len(taskModel.Hosts))
	lookup := h.lookup
	if lookup == nil {
		lookup = currentNode
	}
	var nodes sync.WaitGroup
	for index, host := range taskModel.Hosts {
		nodes.Go(func() {
			node := retryJob(ctx, taskModel, func() (string, error) {
				target, key, err := lookup(int(host.HostId))
				if err != nil {
					return "", fmt.Errorf("读取节点身份失败: %w", err)
				}
				request := &pb.TaskRequest{Timeout: int32(taskModel.Timeout), Command: taskModel.Command, Id: taskUniqueId}
				defer clear(key)
				return DispatchNodeCommand(ctx, target, key, request)
			})
			errorMessage := ""
			if node.Err != nil {
				errorMessage = node.Err.Error()
			}
			node.Result = fmt.Sprintf("主机: [%s-%s:%d]\n%s\n%s\n\n", host.Alias, host.Name, host.Port, errorMessage, node.Result)
			results[index] = node
		})
	}
	nodes.Wait()

	var result TaskResult
	var output strings.Builder
	for _, node := range results {
		output.WriteString(node.Result)
		if node.Err != nil && result.Err == nil {
			result.Err = node.Err
		}
		result.RetryTimes = max(result.RetryTimes, node.RetryTimes)
	}
	result.Result = output.String()
	return result
}

// taskLogHostname keeps whole labels for the UI's <br>-separated display.
// TaskLog.hostname is VARCHAR(128) on existing installations.
func taskLogHostname(hosts []models.TaskHostDetail) string {
	const limit = 128
	var summary strings.Builder
	used := 0
	fitBytes, fitHosts := 0, 0
	for i, host := range hosts {
		label := host.Alias + " - " + host.Name + "<br>"
		used += utf8.RuneCountInString(label)
		if used > limit {
			return fmt.Sprintf("%s… (+%d)", summary.String()[:fitBytes], len(hosts)-fitHosts)
		}
		summary.WriteString(label)
		if remaining := len(hosts) - i - 1; remaining > 0 {
			marker := fmt.Sprintf("… (+%d)", remaining)
			if used+utf8.RuneCountInString(marker) <= limit {
				fitBytes, fitHosts = summary.Len(), i+1
			}
		}
	}
	return summary.String()
}

// 创建任务日志
func createTaskLog(taskModel models.Task, status models.Status) (int64, error) {
	if taskModel.DisableExecutionLog {
		// Signed RPC and the notification outbox still need a positive run ID.
		// Reserve the high range for ephemeral IDs, not auto-increment rows.
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return 0, err
		}
		return int64(binary.BigEndian.Uint64(buf[:])&((1<<62)-1)) | (1 << 62), nil
	}
	taskLogModel := new(models.TaskLog)
	taskLogModel.TaskId = taskModel.Id
	taskLogModel.Name = taskModel.Name
	taskLogModel.Spec = taskModel.Spec
	taskLogModel.Protocol = taskModel.Protocol
	taskLogModel.Command = taskModel.Command
	taskLogModel.Timeout = taskModel.Timeout
	if taskModel.Protocol == models.TaskRPC {
		taskLogModel.Hostname = taskLogHostname(taskModel.Hosts)
	}
	taskLogModel.StartTime = time.Now()
	taskLogModel.Status = status
	insertId, err := taskLogModel.Create()

	return insertId, err
}

func executeScheduledRun(ctx context.Context, taskModel models.Task, handler Handler) {
	if ctx.Err() != nil {
		return
	}
	epochCtx := ctx
	taskLogID, err := createTaskLog(taskModel, models.Running)
	if err != nil {
		logger.Errorf("写入运行日志失败#任务ID-%d", taskModel.Id)
		return
	}
	if taskLogID <= 0 {
		return
	}
	if taskModel.Protocol == models.TaskRPC {
		var finish func()
		ctx, finish = registerShellRun(ctx, taskModel.Id, taskLogID)
		defer finish()
	}
	if !taskModel.DisableExecutionLog {
		logger.Infof("开始执行任务#任务ID-%d#运行ID-%d", taskModel.Id, taskLogID)
	}
	taskResult := execJobContext(ctx, handler, taskModel, taskLogID)
	if epochCtx.Err() != nil {
		// The next lease owner will reconcile this ambiguous outcome. A manual
		// Shell stop only cancels the child context and is still recorded here.
		return
	}
	afterExecJob(taskModel, taskResult, taskLogID)
	if !taskModel.DisableExecutionLog {
		logger.Infof("任务执行结束#任务ID-%d#运行ID-%d#失败-%t", taskModel.Id, taskLogID, taskResult.Err != nil)
	}
}

func createHandler(taskModel models.Task) Handler {
	var handler Handler = nil
	switch taskModel.Protocol {
	case models.TaskHTTP:
		handler = new(HTTPHandler)
	case models.TaskRPC:
		handler = new(RPCHandler)
	}

	return handler
}

// 执行依赖任务, 多个任务并发执行
func execDependencyTask(taskModel models.Task, taskResult TaskResult) {
	// 父任务才能执行子任务
	if taskModel.Level != models.TaskLevelParent {
		return
	}

	// 是否存在子任务
	dependencyTaskId := strings.TrimSpace(taskModel.DependencyTaskId)
	if dependencyTaskId == "" {
		return
	}

	// 父子任务关系为强依赖, 父任务执行失败, 不执行依赖任务
	if taskModel.DependencyStatus == models.TaskDependencyStatusStrong && taskResult.Err != nil {
		logger.Infof("父子任务为强依赖关系, 父任务执行失败, 不运行依赖任务#主任务ID-%d", taskModel.Id)
		return
	}

	// 获取子任务
	model := new(models.Task)
	tasks, err := model.GetDependencyTaskList(dependencyTaskId)
	if err != nil {
		logger.Errorf("获取依赖任务失败#主任务ID-%d#%s", taskModel.Id, err.Error())
		return
	}
	if len(tasks) == 0 {
		logger.Errorf("依赖任务列表为空#主任务ID-%d", taskModel.Id)
	}
	for _, task := range tasks {
		task.Spec = fmt.Sprintf("依赖任务(主任务ID-%d)", taskModel.Id)
		ServiceTask.Run(task)
	}
}

// 执行具体任务
func recordPanic(result *TaskResult) {
	if value := recover(); value != nil {
		result.Err = fmt.Errorf("任务执行异常: %v", value)
		result.Result = result.Err.Error()
		logger.Errorf("任务执行异常#%T\n%s", value, debug.Stack())
	}
}

func execJobContext(ctx context.Context, handler Handler, taskModel models.Task, taskUniqueId int64) (result TaskResult) {
	defer recordPanic(&result)
	if rpcHandler, ok := handler.(*RPCHandler); ok {
		return rpcHandler.run(ctx, taskModel, taskUniqueId)
	}
	if httpHandler, ok := handler.(*HTTPHandler); ok {
		return retryJob(ctx, taskModel, func() (string, error) { return httpHandler.run(ctx, taskModel, taskUniqueId) })
	}
	return retryJob(ctx, taskModel, func() (string, error) { return handler.Run(taskModel, taskUniqueId) })
}

func stoppedResult(result TaskResult, err error) TaskResult {
	if errors.Is(err, errSchedulerStopping) {
		result.Err = errSchedulerStopping
	} else {
		result.Err = fmt.Errorf("手动停止: %w", err)
	}
	if result.Result == "" {
		result.Result = result.Err.Error()
	} else {
		result.Result += "\n" + result.Err.Error()
	}
	return result
}

func retryJob(ctx context.Context, taskModel models.Task, run func() (string, error)) (result TaskResult) {
	defer recordPanic(&result)
	permit, _ := ctx.Value(attemptPermitKey{}).(*jobAttemptPermit)
	for attempt := 0; ; attempt++ {
		if err := context.Cause(ctx); err != nil {
			return stoppedResult(result, err)
		}
		if permit != nil && !permit.acquire(ctx) {
			return stoppedResult(result, context.Cause(ctx))
		}
		func() {
			if permit != nil {
				defer permit.release()
			}
			if ctx.Err() == nil {
				result.RetryTimes = int8(attempt)
				result.Result, result.Err = run()
			}
		}()
		if err := context.Cause(ctx); err != nil {
			return stoppedResult(result, err)
		}
		if result.Err == nil || rpcClient.IsUncertainExecution(result.Err) || attempt >= int(taskModel.RetryTimes) {
			return result
		}

		logger.Warnf("任务执行失败#任务ID-%d#准备重试第%d次", taskModel.Id, attempt+1)
		interval := time.Duration(taskModel.RetryInterval) * time.Second
		if interval <= 0 {
			interval = time.Duration(attempt+1) * time.Minute
		}
		timer := time.NewTimer(interval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return stoppedResult(result, context.Cause(ctx))
		}
	}
}
