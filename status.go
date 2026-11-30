package kgwbundle

// CollectorStatus is the outcome of one collector.
type CollectorStatus string

// Collector statuses.
const (
	// CollectorOK means every item was collected.
	CollectorOK CollectorStatus = "ok"
	// CollectorPartial means some items failed or were dropped.
	CollectorPartial CollectorStatus = "partial"
	// CollectorFailed means the collector returned an error or panicked.
	CollectorFailed CollectorStatus = "failed"
	// CollectorSkipped means the collector had nothing to run on.
	CollectorSkipped CollectorStatus = "skipped"
	// CollectorTimeout means the collection deadline ended the collector.
	CollectorTimeout CollectorStatus = "timeout"
)

// ItemStatus is the outcome of one item.
type ItemStatus string

// Item statuses.
const (
	// ItemOK means the item was written.
	ItemOK ItemStatus = "ok"
	// ItemSkipped means the item was not applicable or left out on purpose.
	ItemSkipped ItemStatus = "skipped"
	// ItemDenied means the API server refused access.
	ItemDenied ItemStatus = "denied"
	// ItemDisabled means the endpoint is switched off.
	ItemDisabled ItemStatus = "disabled"
	// ItemFailed means the capture failed.
	ItemFailed ItemStatus = "failed"
	// ItemTimeout means the capture timed out.
	ItemTimeout ItemStatus = "timeout"
	// ItemDropped means the writer left the item out, for example over budget.
	ItemDropped ItemStatus = "dropped"
)
