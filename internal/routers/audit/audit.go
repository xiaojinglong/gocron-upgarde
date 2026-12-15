package audit

import (
	"encoding/json"
	"net/http"
	"reflect"
	"time"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/routers/user"
	"gopkg.in/macaron.v1"
)

type ResourceID func(*macaron.Context) int64

func PathID(ctx *macaron.Context) int64 { return ctx.ParamsInt64(":id") }

func QueryID(ctx *macaron.Context) int64 { return ctx.QueryInt64("id") }

func SelfID(ctx *macaron.Context) int64 { return int64(user.Uid(ctx)) }

// DataID resolves a target identifier stored by a handler before the response
// finishes, for downloads whose URL identifies an attachment rather than a host.
func DataID(key string) ResourceID {
	return func(ctx *macaron.Context) int64 {
		id, _ := ctx.Data[key].(int64)
		return id
	}
}

// BoundID reads just the identifier from the form already decoded by the
// route binder. It never reads or buffers the request body itself.
func BoundID[T any](id func(T) int64) ResourceID {
	t := reflect.TypeFor[T]()
	return func(ctx *macaron.Context) int64 {
		v := ctx.GetVal(t)
		if v.IsValid() {
			return id(v.Interface().(T))
		}
		return 0
	}
}

func Record(action, resource string, target ResourceID) macaron.Handler {
	return record(action, resource, target, false, persist)
}

// Attachment records a binary download without inspecting its contents.
func Attachment(action, resource string, target ResourceID) macaron.Handler {
	return recordResponse(action, resource, target, false, true, persist)
}

// Signed must be registered after the API signature middleware.
func Signed(action, resource string, target ResourceID) macaron.Handler {
	return record(action, resource, target, true, persist)
}

func persist(entry models.OperationAudit) {
	if _, err := models.Db.Insert(&entry); err != nil {
		// Do not print database errors that may embed connection or row data.
		logger.Warnf("operation audit write failed: action=%s resource=%s", entry.Action, entry.Resource)
	}
}

func record(action, resource string, target ResourceID, signed bool, save func(models.OperationAudit)) macaron.Handler {
	return recordResponse(action, resource, target, signed, false, save)
}

func recordResponse(action, resource string, target ResourceID, signed, attachment bool, save func(models.OperationAudit)) macaron.Handler {
	return func(ctx *macaron.Context) {
		entry := models.OperationAudit{Action: action, Resource: resource, Outcome: "failure"}
		if signed {
			entry.Actor = "signed_api"
		} else {
			entry.ActorID, entry.Actor = user.Uid(ctx), user.Username(ctx)
			if entry.ActorID <= 0 {
				return
			}
		}
		original := ctx.Resp
		writer := &outcomeWriter{ResponseWriter: original, attachment: attachment}
		ctx.Resp = writer
		ctx.MapTo(writer, (*http.ResponseWriter)(nil))
		defer func() {
			ctx.Resp = original
			ctx.MapTo(original, (*http.ResponseWriter)(nil))
			if target != nil {
				entry.ResourceID = max(0, target(ctx))
			}
			entry.Created = time.Now()
			save(entry)
		}()
		ctx.Next()
		if original.Status() >= 200 && original.Status() < 300 && writer.success {
			entry.Outcome = "success"
		}
	}
}

type outcomeWriter struct {
	macaron.ResponseWriter
	success    bool
	attachment bool
}

func (w *outcomeWriter) Write(b []byte) (int, error) {
	contentType := w.Header().Get("Content-Type")
	if w.attachment && (contentType == "application/zip" || contentType == "application/octet-stream") {
		n, err := w.ResponseWriter.Write(b)
		w.success = err == nil && n == len(b) && n > 0
		return n, err
	}
	// The app's mutation handlers return one small JSON response. Parse only
	// its status code; do not retain or log any request/response contents.
	var result struct {
		Code *int `json:"code"`
	}
	w.success = len(b) <= 4096 && json.Unmarshal(b, &result) == nil && result.Code != nil && *result.Code == utils.ResponseSuccess
	return w.ResponseWriter.Write(b)
}
