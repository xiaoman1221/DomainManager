package handlers

import "DomainManager/services"

const (
	domainNotExpiredSQL = services.DomainNotExpiredSQL
	domainPastSQL       = services.DomainPastSQL
	domainExpiring30SQL = services.DomainExpiring30SQL
	domainExpiring7SQL  = services.DomainExpiring7SQL

	certNotExpiredSQL = services.CertNotExpiredSQL
	certPastSQL       = services.CertPastSQL
	certExpiring30SQL = services.CertExpiring30SQL
	certExpiring7SQL  = services.CertExpiring7SQL
)
