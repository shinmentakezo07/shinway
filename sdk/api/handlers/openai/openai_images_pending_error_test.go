package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shinmentakezo07/shinway/v7/internal/interfaces"
)

func TestForwardRawImageStreamEmitsPendingErrorOnDataClose(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/generations", nil)

	data := make(chan []byte)
	close(data)
	errs := make(chan *interfaces.ErrorMessage, 1)
	errs <- &interfaces.ErrorMessage{StatusCode: http.StatusBadGateway, Error: errors.New("upstream failed")}

	h := &OpenAIAPIHandler{}
	h.forwardRawImageStream(context.Background(), c, func(error) {}, data, errs)

	if body := recorder.Body.String(); !strings.Contains(body, "upstream failed") {
		t.Fatalf("pending stream error was dropped, body=%q", body)
	}
}
