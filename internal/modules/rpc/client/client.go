package client

import (
	"context"
	"errors"
	"time"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	errUnavailable = errors.New("无法连接远程服务器")
)

// ExecContextSigned runs one signed attempt using its own timeout under the parent context.
func ExecContextSigned(ctx context.Context, ip string, port int, taskReq *pb.TaskRequest, nodeID int64, key string) (string, error) {
	return execContext(ctx, ip, port, taskReq, nodeID, key, nil)
}

type StandaloneKeys = auth.StandaloneKeys

// ExecContextStandalone signs once for the verified TLS peer, never by trying
// multiple command keys against a potentially side-effecting Run operation.
func ExecContextStandalone(ctx context.Context, ip string, port int, taskReq *pb.TaskRequest, nodeID int64, keys StandaloneKeys) (string, error) {
	return execContext(ctx, ip, port, taskReq, nodeID, "", &keys)
}

func execContext(ctx context.Context, ip string, port int, taskReq *pb.TaskRequest, nodeID int64, key string, standalone *StandaloneKeys) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if taskReq == nil {
		return "", errors.New("Shell 任务请求为空")
	}
	request := *taskReq
	if request.Timeout <= 0 || request.Timeout > 86400 {
		request.Timeout = 86400
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(request.Timeout)*time.Second)
	defer cancel()

	c, err := grpcpool.Pool.GetEndpoint(ip, port)
	if err != nil {
		return "", err
	}
	var opts []grpc.CallOption
	if standalone != nil {
		signedCtx, creds := auth.WithStandaloneCommand(ctx, &request, nodeID, *standalone)
		ctx = signedCtx
		opts = append(opts, grpc.PerRPCCredentials(creds))
	} else {
		ctx, err = auth.WithSignedCommand(ctx, &request, nodeID, key)
		if err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	resp, err := c.Run(ctx, &request, opts...)
	if err != nil {
		return parseGRPCError(err)
	}

	if resp.Error == "" {
		return resp.Output, nil
	}

	return resp.Output, errors.New(resp.Error)
}

type uncertainExecutionError struct{ cause error }

func (e *uncertainExecutionError) Error() string { return e.cause.Error() }
func (e *uncertainExecutionError) Unwrap() error { return e.cause }

// IsUncertainExecution reports an RPC error for which no application response
// confirmed the outcome. Consumers should not retry these ambiguous dispatches.
func IsUncertainExecution(err error) bool {
	var uncertain *uncertainExecutionError
	return errors.As(err, &uncertain)
}

func parseGRPCError(err error) (string, error) {
	switch status.Code(err) {
	case codes.Unavailable:
		err = errUnavailable
	case codes.DeadlineExceeded:
		err = errors.New("执行超时, 强制结束")
	case codes.Canceled:
		err = errors.New("手动停止")
	}
	return "", &uncertainExecutionError{cause: err}
}
