package domain

import "errors"

var (
	ErrEmptyName                = errors.New("name must not be empty")
	ErrInvalidStatus            = errors.New("invalid status")
	ErrInvalidTenantQuota       = errors.New("invalid tenant quota or rate limit")
	ErrInvalidVirtualKey        = errors.New("invalid virtual key fields")
	ErrInvalidProtocolMode      = errors.New("invalid channel protocol_mode")
	ErrInvalidChannel           = errors.New("invalid channel fields")
	ErrInvalidRoute             = errors.New("invalid route fields")
	ErrInvalidLedgerEntry       = errors.New("invalid ledger entry fields")
	ErrInvalidAdminUser         = errors.New("invalid admin user fields")
)
