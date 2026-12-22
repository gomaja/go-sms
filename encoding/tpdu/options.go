// SPDX-License-Identifier: MIT

package tpdu

// Option applies a construction option to a TPDU.
type Option interface {
	ApplyTPDUOption(*TPDU) error
}

// DAOption specifies the DA for the TPDU.
type DAOption struct {
	addr Address
}

// ApplyTPDUOption applies the DA to the TPDU.
func (o DAOption) ApplyTPDUOption(t *TPDU) error {
	t.DA = o.addr
	return nil
}

// WithDA creates a DAOption to apply to a TPDU.
func WithDA(addr Address) DAOption {
	return DAOption{addr}
}

// OAOption specifies the OA for the TPDU.
type OAOption struct {
	addr Address
}

// ApplyTPDUOption applies the OA to the TPDU.
func (o OAOption) ApplyTPDUOption(t *TPDU) error {
	t.OA = o.addr
	return nil
}

// WithOA creates a OAOption to apply to a TPDU.
func WithOA(addr Address) OAOption {
	return OAOption{addr}
}

// RAOption sets the recipient address of an SMS-STATUS-REPORT.
type RAOption struct {
	addr Address
}

// WithRA specifies the TP-RA (3GPP TS 23.040 Section 9.2.2.3).
func WithRA(addr Address) RAOption {
	return RAOption{addr}
}

// ApplyTPDUOption sets the recipient address.
func (o RAOption) ApplyTPDUOption(t *TPDU) error {
	t.RA = o.addr
	return nil
}

// UDHOption specifies the UDH for the TPDU.
type UDHOption struct {
	udh UserDataHeader
}

// ApplyTPDUOption applies a copy of the UDH to the TPDU, and sets the TP-UDHI
// to match, as SetUDH does.
func (o UDHOption) ApplyTPDUOption(t *TPDU) error {
	t.SetUDH(o.udh.Clone())
	return nil
}

// WithUDH creates a UDHOption to apply to a TPDU.
//
// The UDH is copied, so the caller may go on to change it, and each TPDU the
// option is applied to gets a copy of its own.
func WithUDH(udh UserDataHeader) UDHOption {
	return UDHOption{udh.Clone()}
}
