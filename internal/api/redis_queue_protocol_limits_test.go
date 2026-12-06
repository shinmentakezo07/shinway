package api

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadRESPArrayLimitedRejectsBulkAboveLimit(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("*1\r\n$2000000\r\n"))
	if _, err := readRESPArrayLimited(reader, redisMaxUnauthBulkLength); err == nil {
		t.Fatal("readRESPArrayLimited() error = nil, want bulk length rejection")
	}
}
