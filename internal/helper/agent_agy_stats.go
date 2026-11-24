package helper

func (agyAgent) ReadStatsTitleRecord(scan *sessionScan, candidate sessionCandidate, ids map[string]bool) (sessionRecord, bool) {
	if id := statsAgyTranscript(candidate.name, "").Session; !ids[id] {
		return sessionRecord{}, false
	}
	return scan.transcript(candidate), true
}
