package library

import "syscall"

// maxWatches is no limit of our own on Linux. The system has one.
const maxWatches = 1 << 30

// remoteTypes are the file systems, by the number that statfs gives them, whose changes can come
// from other computers. FUSE isn't one of them: it also covers local storage pools such as Unraid's
// and mergerfs, where watching works.
var remoteTypes = map[uint32]bool{
	0x6969:     true, // NFS
	0x517b:     true, // SMB
	0xff534d42: true, // CIFS
	0xfe534d42: true, // SMB 2 and later
	0x01021997: true, // 9P, used by virtual machines and WSL
	0x564c:     true, // NCP
	0x5346414f: true, // AFS
	0x73757245: true, // Coda
	0x00c36400: true, // Ceph
	0x0bd00bd0: true, // Lustre
	0x786f4256: true, // VirtualBox shared folders
	0xbacbacbc: true, // VMware shared folders
}

// isRemote reports whether a directory is on a network file system.
func isRemote(dir string) (bool, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return false, err
	}
	// The type has 32 bits, but on some processors it comes as a signed number of more.
	return remoteTypes[uint32(fs.Type)], nil
}
