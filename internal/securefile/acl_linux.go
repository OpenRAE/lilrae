package securefile

// Linux includes the ACL group mask in the permission bits.
func checkExtendedACL(int, uint32) error { return nil }

func hasACLGrant(int) (bool, error) { return false, nil }
