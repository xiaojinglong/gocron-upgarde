package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/go-gomail/gomail"
	"github.com/ouqiang/gocron/internal/models"
)

// Leased deliveries require a bounded SMTP attempt. gomail's dial-and-send
// does not let callers apply a deadline to the whole SMTP session.
func sendOutboxMail(ctx context.Context, config models.Mail, recipient, body string) (bool, error) {
	err := sendSMTP(ctx, config, recipient, body)
	if err == nil {
		return false, nil
	}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return reply.Code >= 400 && reply.Code < 500, fmt.Errorf("SMTP status %d", reply.Code)
	}
	if errors.Is(err, errSMTPRequiresTLS) {
		return false, errSMTPRequiresTLS
	}
	return true, errors.New("SMTP delivery error")
}

var errSMTPRequiresTLS = errors.New("SMTP server does not offer TLS")

func sendSMTP(ctx context.Context, config models.Mail, recipient, body string) error {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(config.Host, strconv.Itoa(config.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return err
		}
	}
	tlsConfig := &tls.Config{ServerName: config.Host, MinVersion: tls.VersionTLS12}
	var smtpConn net.Conn = conn
	if config.Port == 465 {
		smtpConn = tls.Client(conn, tlsConfig)
	}
	client, err := smtp.NewClient(smtpConn, config.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if config.Port != 465 {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errSMTPRequiresTLS
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if err := client.Auth(smtp.PlainAuth("", config.User, config.Password, config.Host)); err != nil {
		return err
	}
	if err := client.Mail(config.User); err != nil {
		return err
	}
	if err := client.Rcpt(recipient); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	message := gomail.NewMessage()
	message.SetHeader("From", config.User)
	message.SetHeader("To", recipient)
	message.SetHeader("Subject", "gocron-定时任务通知")
	message.SetBody("text/html", strings.ReplaceAll(body, "\n", "<br>"))
	if _, err := message.WriteTo(data); err != nil {
		return err
	}
	// DATA acknowledgment defines success; failing QUIT must not cause a duplicate.
	return data.Close()
}
