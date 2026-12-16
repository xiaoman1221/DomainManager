package services

// Calendar-day predicates. date(..., 'localtime') keeps a UTC-midnight expiry
// on its local calendar day.
const (
	DomainNotExpiredSQL = "(expiry_date IS NULL OR date(expiry_date, 'localtime') >= date('now', 'localtime'))"
	DomainPastSQL       = "(expiry_date IS NOT NULL AND date(expiry_date, 'localtime') < date('now', 'localtime'))"
	DomainExpiring30SQL = "(expiry_date IS NOT NULL AND date(expiry_date, 'localtime') >= date('now', 'localtime') AND date(expiry_date, 'localtime') <= date('now', 'localtime', '+30 days'))"
	DomainExpiring7SQL  = "(expiry_date IS NOT NULL AND date(expiry_date, 'localtime') >= date('now', 'localtime') AND date(expiry_date, 'localtime') <= date('now', 'localtime', '+7 days'))"

	CertNotExpiredSQL = "(not_after IS NULL OR date(not_after, 'localtime') >= date('now', 'localtime'))"
	CertPastSQL       = "(not_after IS NOT NULL AND date(not_after, 'localtime') < date('now', 'localtime'))"
	CertExpiring30SQL = "(not_after IS NOT NULL AND date(not_after, 'localtime') >= date('now', 'localtime') AND date(not_after, 'localtime') <= date('now', 'localtime', '+30 days'))"
	CertExpiring7SQL  = "(not_after IS NOT NULL AND date(not_after, 'localtime') >= date('now', 'localtime') AND date(not_after, 'localtime') <= date('now', 'localtime', '+7 days'))"
)
