package localsave

import "os"

func markInternet(p string) {
	_ = os.WriteFile(p+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}
