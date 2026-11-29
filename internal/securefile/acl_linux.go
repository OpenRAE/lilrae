package securefile

import "io/fs"

// Linux includes the ACL group mask in the permission bits.
func checkExtendedACL(int, uint32) error { return nil }

func checkOwnerACL(string, string, int, fs.FileMode) error { return nil }
