package assetplane

import (
	"encoding/binary"
	"fmt"
	"strings"
)

type windowsACE struct {
	TrusteeSID  string
	AccessType  string
	AccessMask  uint32
	Rights      []string
	Inherited   bool
	Inheritance string
}

const (
	seDACLPresent           = 0x0004
	aceFlagObjectInherit    = 0x01
	aceFlagContainerInherit = 0x02
	aceFlagNoPropagate      = 0x04
	aceFlagInheritOnly      = 0x08
	aceFlagInherited        = 0x10
)

// parseWindowsSecurityDescriptor extracts the DACL ACEs from a self-relative
// Windows SECURITY_DESCRIPTOR. It never returns raw descriptor bytes.
func parseWindowsSecurityDescriptor(raw []byte) ([]windowsACE, error) {
	if len(raw) < 20 {
		return nil, fmt.Errorf("security descriptor too short (%d bytes)", len(raw))
	}
	revision := raw[0]
	if revision != 1 && revision != 2 {
		return nil, fmt.Errorf("unsupported security descriptor revision %d", revision)
	}
	control := binary.LittleEndian.Uint16(raw[2:4])
	if control&seDACLPresent == 0 {
		return []windowsACE{}, nil
	}
	daclOffset := int(binary.LittleEndian.Uint32(raw[16:20]))
	if daclOffset <= 0 || daclOffset+8 > len(raw) {
		return nil, fmt.Errorf("security descriptor DACL offset is out of bounds")
	}
	acl := raw[daclOffset:]
	aclSize := int(binary.LittleEndian.Uint16(acl[2:4]))
	aceCount := int(binary.LittleEndian.Uint16(acl[4:6]))
	if aclSize > len(acl) {
		aclSize = len(acl)
	}
	if aclSize < 8 {
		return nil, fmt.Errorf("security descriptor DACL size is invalid")
	}
	offset := 8
	out := make([]windowsACE, 0, aceCount)
	for i := 0; i < aceCount; i++ {
		if offset+4 > aclSize {
			return out, fmt.Errorf("security descriptor ACE %d truncated", i)
		}
		aceType := acl[offset]
		flags := acl[offset+1]
		aceSize := int(binary.LittleEndian.Uint16(acl[offset+2 : offset+4]))
		if aceSize < 8 || offset+aceSize > aclSize {
			return out, fmt.Errorf("security descriptor ACE %d has invalid size %d", i, aceSize)
		}
		body := acl[offset : offset+aceSize]
		offset += aceSize

		accessType := ""
		objectACE := false
		switch aceType {
		case 0x00, 0x05, 0x09, 0x0b:
			accessType = "allow"
		case 0x01, 0x06, 0x0a, 0x0c:
			accessType = "deny"
		case 0x02, 0x07:
			accessType = "audit"
		default:
			continue
		}
		switch aceType {
		case 0x05, 0x06, 0x07, 0x0b, 0x0c:
			objectACE = true
		}
		if len(body) < 8 {
			continue
		}
		mask := binary.LittleEndian.Uint32(body[4:8])
		sidOffset := 8
		if objectACE {
			if len(body) < 12 {
				continue
			}
			objectFlags := binary.LittleEndian.Uint32(body[8:12])
			sidOffset = 12
			if objectFlags&0x01 != 0 {
				sidOffset += 16
			}
			if objectFlags&0x02 != 0 {
				sidOffset += 16
			}
		}
		if sidOffset >= len(body) {
			continue
		}
		sid := parseSIDBytes(body[sidOffset:])
		if sid == "" {
			continue
		}
		out = append(out, windowsACE{
			TrusteeSID:  sid,
			AccessType:  accessType,
			AccessMask:  mask,
			Rights:      accessMaskRights(mask),
			Inherited:   flags&aceFlagInherited != 0,
			Inheritance: aceInheritanceLabel(flags),
		})
	}
	return out, nil
}

func parseSIDBytes(raw []byte) string {
	if len(raw) < 8 {
		return ""
	}
	revision := int(raw[0])
	count := int(raw[1])
	if count > 15 || len(raw) < 8+count*4 {
		return ""
	}
	var authority uint64
	for i := 2; i < 8; i++ {
		authority = authority<<8 | uint64(raw[i])
	}
	parts := []string{fmt.Sprintf("S-%d-%d", revision, authority)}
	for i := 0; i < count; i++ {
		sub := binary.LittleEndian.Uint32(raw[8+i*4 : 12+i*4])
		parts = append(parts, fmt.Sprintf("%d", sub))
	}
	return strings.Join(parts, "-")
}

func accessMaskRights(mask uint32) []string {
	type right struct {
		bit  uint32
		name string
	}
	rights := []right{
		{0x10000000, "GenericAll"},
		{0x40000000, "GenericWrite"},
		{0x20000000, "GenericExecute"},
		{0x80000000, "GenericRead"},
		{0x00040000, "WriteDACL"},
		{0x00080000, "WriteOwner"},
		{0x00010000, "Delete"},
		{0x00020000, "ReadControl"},
		{0x00000001, "CreateChild"},
		{0x00000002, "DeleteChild"},
		{0x00000004, "ListChildren"},
		{0x00000008, "Self"},
		{0x00000010, "ReadProperty"},
		{0x00000020, "WriteProperty"},
		{0x00000040, "DeleteTree"},
		{0x00000080, "ListObject"},
		{0x00000100, "ControlAccess"},
	}
	out := make([]string, 0, 4)
	for _, item := range rights {
		if mask&item.bit != 0 {
			out = append(out, item.name)
		}
	}
	if len(out) == 0 && mask != 0 {
		out = append(out, fmt.Sprintf("0x%08x", mask))
	}
	return out
}

func aceInheritanceLabel(flags byte) string {
	parts := make([]string, 0, 5)
	if flags&aceFlagObjectInherit != 0 {
		parts = append(parts, "object_inherit")
	}
	if flags&aceFlagContainerInherit != 0 {
		parts = append(parts, "container_inherit")
	}
	if flags&aceFlagNoPropagate != 0 {
		parts = append(parts, "no_propagate")
	}
	if flags&aceFlagInheritOnly != 0 {
		parts = append(parts, "inherit_only")
	}
	if flags&aceFlagInherited != 0 {
		parts = append(parts, "inherited")
	}
	return strings.Join(parts, ",")
}

func wellKnownSIDName(sid string) string {
	switch sid {
	case "S-1-5-18":
		return "LOCAL SYSTEM"
	case "S-1-5-19":
		return "LOCAL SERVICE"
	case "S-1-5-20":
		return "NETWORK SERVICE"
	case "S-1-5-11":
		return "Authenticated Users"
	case "S-1-5-32-544":
		return "Administrators"
	case "S-1-5-32-545":
		return "Users"
	case "S-1-5-32-548":
		return "Account Operators"
	case "S-1-5-32-549":
		return "Server Operators"
	case "S-1-5-32-550":
		return "Print Operators"
	case "S-1-5-32-551":
		return "Backup Operators"
	case "S-1-5-32-552":
		return "Replicators"
	case "S-1-5-32-554":
		return "Pre-Windows 2000 Compatible Access"
	case "S-1-5-32-555":
		return "Remote Desktop Users"
	case "S-1-5-32-556":
		return "Network Configuration Operators"
	case "S-1-5-32-557":
		return "Incoming Forest Trust Builders"
	case "S-1-5-32-558":
		return "Performance Monitor Users"
	case "S-1-5-32-559":
		return "Performance Log Users"
	case "S-1-5-32-562":
		return "Distributed COM Users"
	case "S-1-5-32-568":
		return "IIS_IUSRS"
	}
	if strings.HasSuffix(sid, "-512") {
		return "Domain Admins"
	}
	if strings.HasSuffix(sid, "-518") {
		return "Schema Admins"
	}
	if strings.HasSuffix(sid, "-519") {
		return "Enterprise Admins"
	}
	if strings.HasSuffix(sid, "-513") {
		return "Domain Users"
	}
	if strings.HasSuffix(sid, "-515") {
		return "Domain Computers"
	}
	if strings.HasSuffix(sid, "-516") {
		return "Domain Controllers"
	}
	return ""
}
