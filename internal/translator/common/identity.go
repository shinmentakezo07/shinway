package common

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/google/uuid"
)

var (
	claudeIdentityOnce   sync.Once
	claudeIdentityUserID string
)

// ClaudeIdentityUserID returns a stable, process-wide synthetic Claude
// metadata.user_id. Initialization happens once so concurrent request
// translators cannot observe partially initialized identity state.
func ClaudeIdentityUserID() string {
	claudeIdentityOnce.Do(func() {
		account, _ := uuid.NewRandom()
		session, _ := uuid.NewRandom()
		sum := sha256.Sum256([]byte(account.String() + session.String()))
		claudeIdentityUserID = fmt.Sprintf("user_%s_account_%s_session_%s", hex.EncodeToString(sum[:]), account.String(), session.String())
	})
	return claudeIdentityUserID
}
