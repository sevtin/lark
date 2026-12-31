package service

func validAccountLookup(country, phone, accountID string) bool {
	return (accountID != "" && country == "" && phone == "") ||
		(accountID == "" && country != "" && phone != "")
}
