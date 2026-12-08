package redisdb

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/redis/go-redis/v9"
)

// DescribeError turns a Redis or dial error into one sentence the sidebar
// can show inline. Auth failures name the cause; network failures name the
// target. Secrets never appear in the result.
func DescribeError(err error, addr string) string {
	if err == nil {
		return ""
	}
	if redis.IsAuthError(err) {
		return "authentication failed — check the username and password"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var tlsErr *tls.CertificateVerificationError
	if errors.As(err, &tlsErr) {
		return fmt.Sprintf("TLS verification failed against %s: %v — check the server name or trust the server's CA", addr, tlsErr)
	}
	var x509Err x509.UnknownAuthorityError
	if errors.As(err, &x509Err) {
		return fmt.Sprintf("TLS certificate of %s is signed by an unknown authority — trust the CA or set the TLS server name", addr)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("could not reach %s: timed out", addr)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Sprintf("could not reach %s: timed out", addr)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if errors.Is(opErr.Err, syscall.ECONNREFUSED) {
			return fmt.Sprintf("connection refused at %s — is the server running?", addr)
		}
		if errors.Is(opErr.Err, syscall.EHOSTUNREACH) || errors.Is(opErr.Err, syscall.ENETUNREACH) {
			return fmt.Sprintf("no route to %s", addr)
		}
		if opErr.Op == "dial" {
			return fmt.Sprintf("could not reach %s: %v", addr, opErr.Err)
		}
	}
	return err.Error()
}
