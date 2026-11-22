package helper

// spawnClaim is what run/claims/<requestId> holds (protocol §5.8, ADR-0093):
// which side claimed a forwarded batch first, and what it decided.
type spawnClaim struct {
	By    string `json:"by"`
	Allow bool   `json:"allow"`
	At    string `json:"at"`
}

const (
	spawnClaimPhone   = "phone"
	spawnClaimDesktop = "desktop"
	maxSpawnClaim     = 4096
)
