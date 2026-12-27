package observatory

// Observatory supplies a read-only snapshot of outbound health.
type Observatory interface {
	GetObservation() *ObservationResult
}

type BurstObservatory interface {
	Observatory
	Check(tag []string)
}
