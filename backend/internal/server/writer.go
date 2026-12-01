package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ResponseCaptureWriter wraps gin.ResponseWriter to track HTTP status and bytes written
// while preserving the http.ResponseController Unwrap() traversal chain.
type ResponseCaptureWriter struct {
	gin.ResponseWriter
	statusCode  int
	bytesCount  int64
	wroteHeader bool
}

// NewResponseCaptureWriter wraps w with status and byte tracking.
func NewResponseCaptureWriter(w gin.ResponseWriter) *ResponseCaptureWriter {
	return &ResponseCaptureWriter{
		ResponseWriter: w,
		statusCode:     http.StatusOK,
	}
}

// Unwrap returns the underlying http.ResponseWriter so http.NewResponseController
// can reach Flush() and SetWriteDeadline() on the root connection.
func (w *ResponseCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// WriteHeader records the first HTTP status code and delegates to the wrapped writer.
func (w *ResponseCaptureWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.statusCode = code
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeader(code)
}

// WriteHeaderNow records an implicit 200 status if needed and flushes headers immediately.
func (w *ResponseCaptureWriter) WriteHeaderNow() {
	if !w.wroteHeader {
		w.statusCode = w.ResponseWriter.Status()
		if w.statusCode == 0 {
			w.statusCode = http.StatusOK
		}
		w.wroteHeader = true
	}
	w.ResponseWriter.WriteHeaderNow()
}

// Write tracks written bytes and records implicit 200 status if WriteHeader was omitted.
func (w *ResponseCaptureWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.statusCode = http.StatusOK
		w.wroteHeader = true
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytesCount += int64(n)
	return n, err
}

// WriteString tracks written bytes and delegates to the underlying writer.
func (w *ResponseCaptureWriter) WriteString(s string) (int, error) {
	if !w.wroteHeader {
		w.statusCode = http.StatusOK
		w.wroteHeader = true
	}
	n, err := w.ResponseWriter.WriteString(s)
	w.bytesCount += int64(n)
	return n, err
}

// Status returns the captured HTTP status code.
func (w *ResponseCaptureWriter) Status() int {
	if w.wroteHeader {
		return w.statusCode
	}
	return w.ResponseWriter.Status()
}

// BytesWritten returns the total payload bytes written through this wrapper.
func (w *ResponseCaptureWriter) BytesWritten() int64 {
	return w.bytesCount
}
