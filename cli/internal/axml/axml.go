package axml

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"unicode/utf16"
)

const (
	resXMLType            = 0x0003
	resStringPoolType     = 0x0001
	resXMLResourceMapType = 0x0180
	resXMLStartNamespace  = 0x0100
	resXMLEndNamespace    = 0x0101
	resXMLStartElement    = 0x0102
	resXMLEndElement      = 0x0103
	resXMLCData           = 0x0104

	flagSorted = 1 << 0
	flagUTF8   = 1 << 8

	noIndex = uint32(0xFFFFFFFF)

	TypeNull       = uint8(0x00)
	TypeReference  = uint8(0x01)
	TypeString     = uint8(0x03)
	TypeIntDec     = uint8(0x10)
	TypeIntHex     = uint8(0x11)
	TypeIntBoolean = uint8(0x12)

	AndroidNS = "http://schemas.android.com/apk/res/android"

	ResIDLabel            = uint32(0x01010001)
	ResIDName             = uint32(0x01010003)
	ResIDMimeType         = uint32(0x01010026)
	ResIDVersionCode      = uint32(0x0101021b)
	ResIDVersionName      = uint32(0x0101021c)
	ResIDTargetSDKVersion = uint32(0x01010270)
)

type Attr struct {
	NS       uint32
	Name     uint32
	RawValue uint32
	DataType uint8
	Data     uint32
}

type chunk struct {
	typ        uint16
	headerSize uint16
	lineNumber uint32
	comment    uint32

	// Namespace / EndElement
	prefix uint32
	uri    uint32
	ns     uint32
	name   uint32

	// StartElement
	idIndex    uint16
	classIndex uint16
	styleIndex uint16
	attrs      []Attr

	// CData
	cdataType uint8
	cdataData uint32

	// Raw fallback for unknown chunks
	raw []byte
}

type Document struct {
	utf8      bool
	flags     uint32
	strings   []string
	stylesRaw []byte
	styleOffs []uint32
	hasResMap bool
	resMap    []uint32
	chunks    []chunk
}

func Parse(data []byte) (*Document, error) {
	if len(data) < 8 {
		return nil, errors.New("axml: file too short")
	}
	fileType := binary.LittleEndian.Uint16(data[0:2])
	fileHeaderSize := binary.LittleEndian.Uint16(data[2:4])
	fileSize := binary.LittleEndian.Uint32(data[4:8])
	if fileType != resXMLType {
		return nil, fmt.Errorf("axml: unexpected file type 0x%04x", fileType)
	}
	if int(fileHeaderSize) < 8 || int(fileHeaderSize) > len(data) {
		return nil, fmt.Errorf("axml: invalid file header size %d", fileHeaderSize)
	}
	if int(fileSize) > len(data) {
		return nil, fmt.Errorf("axml: truncated file (declared %d, got %d)", fileSize, len(data))
	}

	doc := &Document{}
	off := int(fileHeaderSize)
	end := int(fileSize)
	for off < end {
		if off+8 > end {
			return nil, fmt.Errorf("axml: truncated chunk header at %d", off)
		}
		cType := binary.LittleEndian.Uint16(data[off : off+2])
		cHdrSize := binary.LittleEndian.Uint16(data[off+2 : off+4])
		cSize := binary.LittleEndian.Uint32(data[off+4 : off+8])
		if cSize < 8 || off+int(cSize) > end {
			return nil, fmt.Errorf("axml: invalid chunk size %d at %d", cSize, off)
		}
		if int(cHdrSize) > int(cSize) {
			return nil, fmt.Errorf("axml: invalid chunk header size %d at %d", cHdrSize, off)
		}
		body := data[off : off+int(cSize)]

		switch cType {
		case resStringPoolType:
			if err := doc.parseStringPool(body); err != nil {
				return nil, err
			}
		case resXMLResourceMapType:
			doc.hasResMap = true
			payload := body[cHdrSize:]
			if len(payload)%4 != 0 {
				return nil, errors.New("axml: resource map size not multiple of 4")
			}
			doc.resMap = make([]uint32, len(payload)/4)
			for i := range doc.resMap {
				doc.resMap[i] = binary.LittleEndian.Uint32(payload[i*4 : i*4+4])
			}
		case resXMLStartNamespace, resXMLEndNamespace:
			if len(body) < 24 {
				return nil, errors.New("axml: truncated namespace chunk")
			}
			doc.chunks = append(doc.chunks, chunk{
				typ:        cType,
				headerSize: cHdrSize,
				lineNumber: binary.LittleEndian.Uint32(body[8:12]),
				comment:    binary.LittleEndian.Uint32(body[12:16]),
				prefix:     binary.LittleEndian.Uint32(body[16:20]),
				uri:        binary.LittleEndian.Uint32(body[20:24]),
			})
		case resXMLStartElement:
			c, err := parseStartElement(body, cHdrSize)
			if err != nil {
				return nil, err
			}
			doc.chunks = append(doc.chunks, c)
		case resXMLEndElement:
			if len(body) < 24 {
				return nil, errors.New("axml: truncated end element chunk")
			}
			doc.chunks = append(doc.chunks, chunk{
				typ:        cType,
				headerSize: cHdrSize,
				lineNumber: binary.LittleEndian.Uint32(body[8:12]),
				comment:    binary.LittleEndian.Uint32(body[12:16]),
				ns:         binary.LittleEndian.Uint32(body[16:20]),
				name:       binary.LittleEndian.Uint32(body[20:24]),
			})
		case resXMLCData:
			if len(body) < 28 {
				return nil, errors.New("axml: truncated cdata chunk")
			}
			doc.chunks = append(doc.chunks, chunk{
				typ:        cType,
				headerSize: cHdrSize,
				lineNumber: binary.LittleEndian.Uint32(body[8:12]),
				comment:    binary.LittleEndian.Uint32(body[12:16]),
				name:       binary.LittleEndian.Uint32(body[16:20]),
				cdataType:  body[23],
				cdataData:  binary.LittleEndian.Uint32(body[24:28]),
			})
		default:
			cp := make([]byte, len(body))
			copy(cp, body)
			doc.chunks = append(doc.chunks, chunk{
				typ:        cType,
				headerSize: cHdrSize,
				raw:        cp,
			})
		}

		off += int(cSize)
	}
	return doc, nil
}

func (d *Document) parseStringPool(body []byte) error {
	if len(body) < 28 {
		return errors.New("axml: truncated string pool header")
	}
	strCount := int(binary.LittleEndian.Uint32(body[8:12]))
	styleCount := int(binary.LittleEndian.Uint32(body[12:16]))
	flags := binary.LittleEndian.Uint32(body[16:20])
	stringsStart := int(binary.LittleEndian.Uint32(body[20:24]))
	stylesStart := int(binary.LittleEndian.Uint32(body[24:28]))

	d.flags = flags
	d.utf8 = (flags & flagUTF8) != 0

	if 28+strCount*4+styleCount*4 > len(body) {
		return errors.New("axml: truncated string pool offsets")
	}
	strOffs := make([]uint32, strCount)
	for i := 0; i < strCount; i++ {
		strOffs[i] = binary.LittleEndian.Uint32(body[28+i*4 : 32+i*4])
	}
	if styleCount > 0 {
		d.styleOffs = make([]uint32, styleCount)
		base := 28 + strCount*4
		for i := 0; i < styleCount; i++ {
			d.styleOffs[i] = binary.LittleEndian.Uint32(body[base+i*4 : base+4+i*4])
		}
		if stylesStart > len(body) {
			return errors.New("axml: invalid stylesStart")
		}
		d.stylesRaw = append([]byte(nil), body[stylesStart:]...)
	}

	d.strings = make([]string, strCount)
	for i, rel := range strOffs {
		pos := stringsStart + int(rel)
		if pos >= len(body) {
			return fmt.Errorf("axml: string %d offset out of bounds", i)
		}
		if d.utf8 {
			_, n1 := readUTF8Len(body[pos:])
			pos += n1
			byteLen, n2 := readUTF8Len(body[pos:])
			pos += n2
			if pos+byteLen > len(body) {
				return fmt.Errorf("axml: utf8 string %d truncated", i)
			}
			d.strings[i] = string(body[pos : pos+byteLen])
		} else {
			u16Len, n := readUTF16Len(body[pos:])
			pos += n
			if pos+u16Len*2 > len(body) {
				return fmt.Errorf("axml: utf16 string %d truncated", i)
			}
			units := make([]uint16, u16Len)
			for j := 0; j < u16Len; j++ {
				units[j] = binary.LittleEndian.Uint16(body[pos+j*2 : pos+j*2+2])
			}
			d.strings[i] = string(utf16.Decode(units))
		}
	}
	return nil
}

func parseStartElement(body []byte, hdrSize uint16) (chunk, error) {
	if len(body) < 36 {
		return chunk{}, errors.New("axml: truncated start element chunk")
	}
	attrStart := int(binary.LittleEndian.Uint16(body[24:26]))
	attrSize := int(binary.LittleEndian.Uint16(body[26:28]))
	attrCount := int(binary.LittleEndian.Uint16(body[28:30]))
	if attrSize != 20 {
		return chunk{}, fmt.Errorf("axml: unsupported attrSize %d", attrSize)
	}
	attrBase := int(hdrSize) + attrStart
	if attrBase+attrCount*attrSize > len(body) {
		return chunk{}, errors.New("axml: truncated element attributes")
	}
	attrs := make([]Attr, attrCount)
	for i := 0; i < attrCount; i++ {
		p := attrBase + i*attrSize
		attrs[i] = Attr{
			NS:       binary.LittleEndian.Uint32(body[p : p+4]),
			Name:     binary.LittleEndian.Uint32(body[p+4 : p+8]),
			RawValue: binary.LittleEndian.Uint32(body[p+8 : p+12]),
			DataType: body[p+15],
			Data:     binary.LittleEndian.Uint32(body[p+16 : p+20]),
		}
	}
	return chunk{
		typ:        resXMLStartElement,
		headerSize: hdrSize,
		lineNumber: binary.LittleEndian.Uint32(body[8:12]),
		comment:    binary.LittleEndian.Uint32(body[12:16]),
		ns:         binary.LittleEndian.Uint32(body[16:20]),
		name:       binary.LittleEndian.Uint32(body[20:24]),
		idIndex:    binary.LittleEndian.Uint16(body[30:32]),
		classIndex: binary.LittleEndian.Uint16(body[32:34]),
		styleIndex: binary.LittleEndian.Uint16(body[34:36]),
		attrs:      attrs,
	}, nil
}

func (d *Document) Bytes() []byte {
	var body bytes.Buffer
	d.writeStringPool(&body)
	if d.hasResMap || len(d.resMap) > 0 {
		d.writeResourceMap(&body)
	}
	for _, c := range d.chunks {
		switch c.typ {
		case resXMLStartNamespace, resXMLEndNamespace:
			var b [24]byte
			binary.LittleEndian.PutUint16(b[0:2], c.typ)
			binary.LittleEndian.PutUint16(b[2:4], 16)
			binary.LittleEndian.PutUint32(b[4:8], 24)
			binary.LittleEndian.PutUint32(b[8:12], c.lineNumber)
			binary.LittleEndian.PutUint32(b[12:16], c.comment)
			binary.LittleEndian.PutUint32(b[16:20], c.prefix)
			binary.LittleEndian.PutUint32(b[20:24], c.uri)
			body.Write(b[:])
		case resXMLStartElement:
			cSize := uint32(36 + len(c.attrs)*20)
			var hdr [36]byte
			binary.LittleEndian.PutUint16(hdr[0:2], resXMLStartElement)
			binary.LittleEndian.PutUint16(hdr[2:4], 16)
			binary.LittleEndian.PutUint32(hdr[4:8], cSize)
			binary.LittleEndian.PutUint32(hdr[8:12], c.lineNumber)
			binary.LittleEndian.PutUint32(hdr[12:16], c.comment)
			binary.LittleEndian.PutUint32(hdr[16:20], c.ns)
			binary.LittleEndian.PutUint32(hdr[20:24], c.name)
			binary.LittleEndian.PutUint16(hdr[24:26], 20)
			binary.LittleEndian.PutUint16(hdr[26:28], 20)
			binary.LittleEndian.PutUint16(hdr[28:30], uint16(len(c.attrs)))
			binary.LittleEndian.PutUint16(hdr[30:32], c.idIndex)
			binary.LittleEndian.PutUint16(hdr[32:34], c.classIndex)
			binary.LittleEndian.PutUint16(hdr[34:36], c.styleIndex)
			body.Write(hdr[:])
			for _, a := range c.attrs {
				var ab [20]byte
				binary.LittleEndian.PutUint32(ab[0:4], a.NS)
				binary.LittleEndian.PutUint32(ab[4:8], a.Name)
				binary.LittleEndian.PutUint32(ab[8:12], a.RawValue)
				binary.LittleEndian.PutUint16(ab[12:14], 8)
				ab[14] = 0
				ab[15] = a.DataType
				binary.LittleEndian.PutUint32(ab[16:20], a.Data)
				body.Write(ab[:])
			}
		case resXMLEndElement:
			var b [24]byte
			binary.LittleEndian.PutUint16(b[0:2], resXMLEndElement)
			binary.LittleEndian.PutUint16(b[2:4], 16)
			binary.LittleEndian.PutUint32(b[4:8], 24)
			binary.LittleEndian.PutUint32(b[8:12], c.lineNumber)
			binary.LittleEndian.PutUint32(b[12:16], c.comment)
			binary.LittleEndian.PutUint32(b[16:20], c.ns)
			binary.LittleEndian.PutUint32(b[20:24], c.name)
			body.Write(b[:])
		case resXMLCData:
			var b [28]byte
			binary.LittleEndian.PutUint16(b[0:2], resXMLCData)
			binary.LittleEndian.PutUint16(b[2:4], 16)
			binary.LittleEndian.PutUint32(b[4:8], 28)
			binary.LittleEndian.PutUint32(b[8:12], c.lineNumber)
			binary.LittleEndian.PutUint32(b[12:16], c.comment)
			binary.LittleEndian.PutUint32(b[16:20], c.name)
			binary.LittleEndian.PutUint16(b[20:22], 8)
			b[22] = 0
			b[23] = c.cdataType
			binary.LittleEndian.PutUint32(b[24:28], c.cdataData)
			body.Write(b[:])
		default:
			body.Write(c.raw)
		}
	}

	var out bytes.Buffer
	var fileHdr [8]byte
	binary.LittleEndian.PutUint16(fileHdr[0:2], resXMLType)
	binary.LittleEndian.PutUint16(fileHdr[2:4], 8)
	binary.LittleEndian.PutUint32(fileHdr[4:8], uint32(8+body.Len()))
	out.Write(fileHdr[:])
	out.Write(body.Bytes())
	return out.Bytes()
}

func (d *Document) writeStringPool(dst *bytes.Buffer) {
	var strData bytes.Buffer
	strOffs := make([]uint32, len(d.strings))
	for i, s := range d.strings {
		strOffs[i] = uint32(strData.Len())
		if d.utf8 {
			u16Len := len(utf16.Encode([]rune(s)))
			writeUTF8Len(&strData, u16Len)
			writeUTF8Len(&strData, len(s))
			strData.WriteString(s)
			strData.WriteByte(0)
		} else {
			units := utf16.Encode([]rune(s))
			writeUTF16Len(&strData, len(units))
			for _, u := range units {
				var ub [2]byte
				binary.LittleEndian.PutUint16(ub[:], u)
				strData.Write(ub[:])
			}
			strData.Write([]byte{0, 0})
		}
	}
	for strData.Len()%4 != 0 {
		strData.WriteByte(0)
	}

	strCount := len(d.strings)
	styleCount := len(d.styleOffs)
	stringsStart := uint32(28 + strCount*4 + styleCount*4)
	stylesStart := uint32(0)
	if styleCount > 0 {
		stylesStart = stringsStart + uint32(strData.Len())
	}
	chunkSize := stringsStart + uint32(strData.Len()) + uint32(len(d.stylesRaw))

	var hdr [28]byte
	binary.LittleEndian.PutUint16(hdr[0:2], resStringPoolType)
	binary.LittleEndian.PutUint16(hdr[2:4], 28)
	binary.LittleEndian.PutUint32(hdr[4:8], chunkSize)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(strCount))
	binary.LittleEndian.PutUint32(hdr[12:16], uint32(styleCount))
	binary.LittleEndian.PutUint32(hdr[16:20], d.flags)
	binary.LittleEndian.PutUint32(hdr[20:24], stringsStart)
	binary.LittleEndian.PutUint32(hdr[24:28], stylesStart)
	dst.Write(hdr[:])

	for _, o := range strOffs {
		var ob [4]byte
		binary.LittleEndian.PutUint32(ob[:], o)
		dst.Write(ob[:])
	}
	for _, o := range d.styleOffs {
		var ob [4]byte
		binary.LittleEndian.PutUint32(ob[:], o)
		dst.Write(ob[:])
	}
	dst.Write(strData.Bytes())
	if styleCount > 0 {
		dst.Write(d.stylesRaw)
	}
}

func (d *Document) writeResourceMap(dst *bytes.Buffer) {
	cSize := uint32(8 + len(d.resMap)*4)
	var hdr [8]byte
	binary.LittleEndian.PutUint16(hdr[0:2], resXMLResourceMapType)
	binary.LittleEndian.PutUint16(hdr[2:4], 8)
	binary.LittleEndian.PutUint32(hdr[4:8], cSize)
	dst.Write(hdr[:])
	for _, id := range d.resMap {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], id)
		dst.Write(b[:])
	}
}

func (d *Document) StringAt(idx uint32) string {
	if idx == noIndex || int(idx) >= len(d.strings) {
		return ""
	}
	return d.strings[idx]
}

func (d *Document) ensureString(s string) uint32 {
	for i := len(d.resMap); i < len(d.strings); i++ {
		if d.strings[i] == s {
			return uint32(i)
		}
	}
	d.flags &^= flagSorted
	idx := uint32(len(d.strings))
	d.strings = append(d.strings, s)
	return idx
}

func (d *Document) ensureResourceString(s string, resID uint32) uint32 {
	for i, id := range d.resMap {
		if id == resID && d.strings[i] == s {
			return uint32(i)
		}
	}
	d.flags &^= flagSorted
	insertAt := uint32(len(d.resMap))
	d.strings = append(d.strings, "")
	copy(d.strings[insertAt+1:], d.strings[insertAt:])
	d.strings[insertAt] = s
	d.resMap = append(d.resMap, resID)
	d.hasResMap = true
	d.shiftStringRefs(insertAt)
	return insertAt
}

func (d *Document) shiftStringRefs(from uint32) {
	shift := func(idx *uint32) {
		if *idx != noIndex && *idx >= from {
			*idx++
		}
	}
	for i := range d.chunks {
		c := &d.chunks[i]
		shift(&c.prefix)
		shift(&c.uri)
		shift(&c.ns)
		shift(&c.name)
		if c.typ == resXMLCData && c.cdataType == TypeString {
			shift(&c.cdataData)
		}
		for j := range c.attrs {
			a := &c.attrs[j]
			shift(&a.NS)
			shift(&a.Name)
			shift(&a.RawValue)
			if a.DataType == TypeString {
				shift(&a.Data)
			}
		}
	}
}

func (d *Document) attrResID(idx uint32) uint32 {
	if idx == noIndex || int(idx) >= len(d.resMap) {
		return 0
	}
	return d.resMap[idx]
}

func (d *Document) findElementIndex(name string) int {
	for i, c := range d.chunks {
		if c.typ == resXMLStartElement && d.StringAt(c.name) == name {
			return i
		}
	}
	return -1
}

func (d *Document) findMatchingEnd(startIdx int) int {
	depth := 0
	for i := startIdx; i < len(d.chunks); i++ {
		switch d.chunks[i].typ {
		case resXMLStartElement:
			depth++
		case resXMLEndElement:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func (d *Document) findAttr(elem *chunk, ns, name string, resID uint32) int {
	for i, a := range elem.attrs {
		if resID != 0 && d.attrResID(a.Name) == resID {
			return i
		}
		if d.StringAt(a.Name) == name && d.StringAt(a.NS) == ns {
			return i
		}
	}
	return -1
}

func (d *Document) setAttrString(elemIdx int, ns, name string, resID uint32, val string) {
	var nsIdx uint32 = noIndex
	if ns != "" {
		nsIdx = d.ensureString(ns)
	}
	var nameIdx uint32
	if resID != 0 {
		nameIdx = d.ensureResourceString(name, resID)
	} else {
		nameIdx = d.ensureString(name)
	}
	valIdx := d.ensureString(val)

	elem := &d.chunks[elemIdx]
	attr := Attr{
		NS:       nsIdx,
		Name:     nameIdx,
		RawValue: valIdx,
		DataType: TypeString,
		Data:     valIdx,
	}
	if pos := d.findAttr(elem, ns, name, resID); pos >= 0 {
		elem.attrs[pos] = attr
		return
	}
	elem.attrs = append(elem.attrs, attr)
	d.sortAttrs(elem)
}

func (d *Document) setAttrInt(elemIdx int, ns, name string, resID uint32, val uint32) {
	var nsIdx uint32 = noIndex
	if ns != "" {
		nsIdx = d.ensureString(ns)
	}
	var nameIdx uint32
	if resID != 0 {
		nameIdx = d.ensureResourceString(name, resID)
	} else {
		nameIdx = d.ensureString(name)
	}

	elem := &d.chunks[elemIdx]
	attr := Attr{
		NS:       nsIdx,
		Name:     nameIdx,
		RawValue: noIndex,
		DataType: TypeIntDec,
		Data:     val,
	}
	if pos := d.findAttr(elem, ns, name, resID); pos >= 0 {
		elem.attrs[pos] = attr
		return
	}
	elem.attrs = append(elem.attrs, attr)
	d.sortAttrs(elem)
}

func (d *Document) sortAttrs(elem *chunk) {
	// Android's ResXMLParser expects attributes with resource IDs in ascending order, followed by non-resource attrs.
	sort.SliceStable(elem.attrs, func(i, j int) bool {
		ri := d.attrResID(elem.attrs[i].Name)
		rj := d.attrResID(elem.attrs[j].Name)
		if ri == 0 && rj == 0 {
			return false
		}
		if ri == 0 {
			return false
		}
		if rj == 0 {
			return true
		}
		return ri < rj
	})
}

func (d *Document) insertChunks(at int, added ...chunk) {
	out := make([]chunk, 0, len(d.chunks)+len(added))
	out = append(out, d.chunks[:at]...)
	out = append(out, added...)
	out = append(out, d.chunks[at:]...)
	d.chunks = out
}

func (d *Document) makeEmptyElement(tag string, attrs []Attr) (chunk, chunk) {
	tagIdx := d.ensureString(tag)
	start := chunk{
		typ:        resXMLStartElement,
		headerSize: 16,
		comment:    noIndex,
		ns:         noIndex,
		name:       tagIdx,
		attrs:      attrs,
	}
	d.sortAttrs(&start)
	end := chunk{
		typ:        resXMLEndElement,
		headerSize: 16,
		comment:    noIndex,
		ns:         noIndex,
		name:       tagIdx,
	}
	return start, end
}

type ManifestPatch struct {
	PackageID   string
	VersionCode uint32
	VersionName string
	Label       string
	TargetSDK   uint32
	Internet    bool
	ShareText   bool
	Activity    string
}

func (d *Document) PatchManifest(p ManifestPatch) error {
	manifestIdx := d.findElementIndex("manifest")
	if manifestIdx < 0 {
		return errors.New("axml: missing <manifest> element")
	}
	if p.PackageID != "" {
		d.setAttrString(manifestIdx, "", "package", 0, p.PackageID)
	}
	if p.VersionCode > 0 {
		d.setAttrInt(manifestIdx, AndroidNS, "versionCode", ResIDVersionCode, p.VersionCode)
	}
	if p.VersionName != "" {
		d.setAttrString(manifestIdx, AndroidNS, "versionName", ResIDVersionName, p.VersionName)
	}

	appIdx := d.findElementIndex("application")
	if appIdx < 0 {
		return errors.New("axml: missing <application> element")
	}
	if p.Label != "" {
		d.setAttrString(appIdx, AndroidNS, "label", ResIDLabel, p.Label)
	}

	if p.TargetSDK > 0 {
		usesSDKIdx := d.findElementIndex("uses-sdk")
		if usesSDKIdx < 0 {
			return errors.New("axml: missing <uses-sdk> element")
		}
		d.setAttrInt(usesSDKIdx, AndroidNS, "targetSdkVersion", ResIDTargetSDKVersion, p.TargetSDK)
	}

	if p.Internet && !d.hasUsesPermission("android.permission.INTERNET") {
		// Resolve resource-mapped attribute names before regular strings so insertion shifting cannot invalidate local indices.
		nameAttrIdx := d.ensureResourceString("name", ResIDName)
		androidNSIdx := d.ensureString(AndroidNS)
		valIdx := d.ensureString("android.permission.INTERNET")
		start, end := d.makeEmptyElement("uses-permission", []Attr{{
			NS:       androidNSIdx,
			Name:     nameAttrIdx,
			RawValue: valIdx,
			DataType: TypeString,
			Data:     valIdx,
		}})
		insertAt := d.findElementIndex("application")
		d.insertChunks(insertAt, start, end)
	}

	if p.ShareText && !d.hasAction("android.intent.action.SEND") {
		activityName := p.Activity
		if activityName == "" {
			activityName = "dev.packmux.MainActivity"
		}
		actIdx := d.findActivityByName(activityName)
		if actIdx < 0 {
			return fmt.Errorf("axml: missing <activity android:name=%q>", activityName)
		}
		actEnd := d.findMatchingEnd(actIdx)
		if actEnd < 0 {
			return fmt.Errorf("axml: unclosed <activity android:name=%q>", activityName)
		}

		// Resolve resource-mapped attribute names before regular strings so insertion shifting cannot invalidate local indices.
		nameAttrIdx := d.ensureResourceString("name", ResIDName)
		mimeAttrIdx := d.ensureResourceString("mimeType", ResIDMimeType)
		androidNSIdx := d.ensureString(AndroidNS)
		actionVal := d.ensureString("android.intent.action.SEND")
		catVal := d.ensureString("android.intent.category.DEFAULT")
		mimeVal := d.ensureString("text/plain")

		ifStart, ifEnd := d.makeEmptyElement("intent-filter", nil)
		actStart, actEndEl := d.makeEmptyElement("action", []Attr{{
			NS: androidNSIdx, Name: nameAttrIdx, RawValue: actionVal, DataType: TypeString, Data: actionVal,
		}})
		catStart, catEndEl := d.makeEmptyElement("category", []Attr{{
			NS: androidNSIdx, Name: nameAttrIdx, RawValue: catVal, DataType: TypeString, Data: catVal,
		}})
		dataStart, dataEndEl := d.makeEmptyElement("data", []Attr{{
			NS: androidNSIdx, Name: mimeAttrIdx, RawValue: mimeVal, DataType: TypeString, Data: mimeVal,
		}})

		d.insertChunks(actEnd, ifStart, actStart, actEndEl, catStart, catEndEl, dataStart, dataEndEl, ifEnd)
	}
	return nil
}

func (d *Document) hasUsesPermission(perm string) bool {
	for _, c := range d.chunks {
		if c.typ != resXMLStartElement || d.StringAt(c.name) != "uses-permission" {
			continue
		}
		if pos := d.findAttr(&c, AndroidNS, "name", ResIDName); pos >= 0 {
			if d.StringAt(c.attrs[pos].Data) == perm {
				return true
			}
		}
	}
	return false
}

func (d *Document) hasAction(action string) bool {
	for _, c := range d.chunks {
		if c.typ != resXMLStartElement || d.StringAt(c.name) != "action" {
			continue
		}
		if pos := d.findAttr(&c, AndroidNS, "name", ResIDName); pos >= 0 {
			if d.StringAt(c.attrs[pos].Data) == action {
				return true
			}
		}
	}
	return false
}

func (d *Document) findActivityByName(name string) int {
	for i, c := range d.chunks {
		if c.typ != resXMLStartElement || d.StringAt(c.name) != "activity" {
			continue
		}
		if pos := d.findAttr(&c, AndroidNS, "name", ResIDName); pos >= 0 {
			if d.StringAt(c.attrs[pos].Data) == name {
				return i
			}
		}
	}
	return -1
}

func readUTF8Len(b []byte) (int, int) {
	if len(b) == 0 {
		return 0, 0
	}
	first := int(b[0])
	if first&0x80 == 0 {
		return first, 1
	}
	if len(b) < 2 {
		return first & 0x7F, 1
	}
	return ((first & 0x7F) << 8) | int(b[1]), 2
}

func writeUTF8Len(dst *bytes.Buffer, n int) {
	if n > 0x7F {
		dst.WriteByte(byte(0x80 | ((n >> 8) & 0x7F)))
		dst.WriteByte(byte(n & 0xFF))
		return
	}
	dst.WriteByte(byte(n))
}

func readUTF16Len(b []byte) (int, int) {
	if len(b) < 2 {
		return 0, 0
	}
	first := int(binary.LittleEndian.Uint16(b[0:2]))
	if first&0x8000 == 0 {
		return first, 2
	}
	if len(b) < 4 {
		return first & 0x7FFF, 2
	}
	second := int(binary.LittleEndian.Uint16(b[2:4]))
	return ((first & 0x7FFF) << 16) | second, 4
}

func writeUTF16Len(dst *bytes.Buffer, n int) {
	var b [4]byte
	if n > 0x7FFF {
		binary.LittleEndian.PutUint16(b[0:2], uint16(0x8000|((n>>16)&0x7FFF)))
		binary.LittleEndian.PutUint16(b[2:4], uint16(n&0xFFFF))
		dst.Write(b[:4])
		return
	}
	binary.LittleEndian.PutUint16(b[0:2], uint16(n))
	dst.Write(b[:2])
}
