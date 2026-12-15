package httpclient

// http-client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

type ResponseWrapper struct {
	StatusCode int
	Body       string
	Header     http.Header
}

const maxResponseBytes = 1 << 20

func Get(url string, timeout int) ResponseWrapper {
	return GetContext(context.Background(), url, timeout)
}

func GetContext(ctx context.Context, url string, timeout int) ResponseWrapper {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return createRequestError(err)
	}

	return request(req, timeout)
}

func PostParams(url string, params string, timeout int) ResponseWrapper {
	return PostParamsContext(context.Background(), url, params, timeout)
}

func PostParamsContext(ctx context.Context, url string, params string, timeout int) ResponseWrapper {
	buf := bytes.NewBufferString(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, buf)
	if err != nil {
		return createRequestError(err)
	}
	req.Header.Set("Content-type", "application/x-www-form-urlencoded")

	return request(req, timeout)
}

func PostJson(url string, body string, timeout int) ResponseWrapper {
	buf := bytes.NewBufferString(body)
	req, err := http.NewRequest("POST", url, buf)
	if err != nil {
		return createRequestError(err)
	}
	req.Header.Set("Content-type", "application/json")

	return request(req, timeout)
}

func request(req *http.Request, timeout int) ResponseWrapper {
	wrapper := ResponseWrapper{StatusCode: 0, Body: "", Header: make(http.Header)}
	client := &http.Client{}
	if timeout > 0 {
		client.Timeout = time.Duration(timeout) * time.Second
	}
	setRequestHeader(req)
	resp, err := client.Do(req)
	if err != nil {
		if timeout > 0 && errors.Is(err, context.DeadlineExceeded) && req.Context().Err() == nil {
			wrapper.Body = fmt.Sprintf("HTTP 请求超时：等待响应超过 %d 秒，请检查目标服务或调大任务超时时间。", timeout)
			return wrapper
		}
		wrapper.Body = fmt.Sprintf("执行HTTP请求错误-%s", err.Error())
		return wrapper
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if timeout > 0 && errors.Is(err, context.DeadlineExceeded) && req.Context().Err() == nil {
			wrapper.Body = fmt.Sprintf("HTTP 请求超时：%d 秒内未读完响应，请检查目标服务或调大任务超时时间。", timeout)
			return wrapper
		}
		wrapper.Body = fmt.Sprintf("读取HTTP请求返回值失败-%s", err.Error())
		return wrapper
	}
	wrapper.StatusCode = resp.StatusCode
	wrapper.Body = string(body)
	if len(body) > maxResponseBytes {
		wrapper.Body = string(body[:maxResponseBytes]) + "\n[response truncated]"
	}
	wrapper.Header = resp.Header

	return wrapper
}

func setRequestHeader(req *http.Request) {
	req.Header.Set("User-Agent", "golang/gocron")
}

func createRequestError(err error) ResponseWrapper {
	errorMessage := fmt.Sprintf("创建HTTP请求错误-%s", err.Error())
	return ResponseWrapper{0, errorMessage, make(http.Header)}
}
