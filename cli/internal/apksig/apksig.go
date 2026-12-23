package apksig

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

const (
	eocdSignature        = 0x06054b50
	eocdMinSize          = 22
	eocdMaxComment       = 0xFFFF
	eocdCDOffsetField    = 16
	eocdCDSizeField      = 12
	eocdCommentLenField  = 20
	apkSigBlockMagic     = "APK Sig Block 42"
	apkSigSchemeV2ID     = uint32(0x7109871a)
	algRSAPKCS1v15SHA256 = uint32(0x0103)
	algECDSAP256SHA256   = uint32(0x0201)
	digestChunkSize      = 1024 * 1024
)

func SignFile(inputAPK, outputAPK string, key crypto.Signer, cert *x509.Certificate) error {
	apkBytes, err := os.ReadFile(inputAPK)
	if err != nil {
		return fmt.Errorf("apksig: read input APK %s: %w", inputAPK, err)
	}
	signed, err := Sign(apkBytes, key, cert)
	if err != nil {
		return err
	}
	if err := os.WriteFile(outputAPK, signed, 0o644); err != nil {
		return fmt.Errorf("apksig: write signed APK %s: %w", outputAPK, err)
	}
	return nil
}

func Sign(apkBytes []byte, key crypto.Signer, cert *x509.Certificate) ([]byte, error) {
	if key == nil || cert == nil {
		return nil, errors.New("apksig: private key and certificate are required")
	}
	algID, err := algorithmIDForKey(key)
	if err != nil {
		return nil, err
	}

	eocdOff, cdOff, _, err := findZipSections(apkBytes)
	if err != nil {
		return nil, err
	}

	section1 := apkBytes[:cdOff]
	section2 := apkBytes[cdOff:eocdOff]
	eocdForDigest := append([]byte(nil), apkBytes[eocdOff:]...)
	// Per APK Signature Scheme v2, digest EOCD with CD offset pointing at the APK Signing Block start.
	binary.LittleEndian.PutUint32(eocdForDigest[eocdCDOffsetField:eocdCDOffsetField+4], uint32(cdOff))

	contentDigest := computeChunkedSHA256(section1, section2, eocdForDigest)

	pubDER, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("apksig: marshal public key: %w", err)
	}

	signedData := buildSignedData(algID, contentDigest, cert.Raw)
	sigBytes, err := signDigest(key, signedData)
	if err != nil {
		return nil, err
	}

	signerBytes := buildSigner(signedData, algID, sigBytes, pubDER)
	v2Value := lpBytes(lpBytes(signerBytes))
	sigBlock := buildAPKSigningBlock(apkSigSchemeV2ID, v2Value)

	eocdOut := append([]byte(nil), apkBytes[eocdOff:]...)
	binary.LittleEndian.PutUint32(eocdOut[eocdCDOffsetField:eocdCDOffsetField+4], uint32(uint64(cdOff)+uint64(len(sigBlock))))

	var out bytes.Buffer
	out.Grow(len(apkBytes) + len(sigBlock))
	out.Write(section1)
	out.Write(sigBlock)
	out.Write(section2)
	out.Write(eocdOut)
	return out.Bytes(), nil
}

func algorithmIDForKey(key crypto.Signer) (uint32, error) {
	switch k := key.(type) {
	case *rsa.PrivateKey:
		return algRSAPKCS1v15SHA256, nil
	case *ecdsa.PrivateKey:
		if k.Curve != elliptic.P256() {
			return 0, fmt.Errorf("apksig: unsupported ECDSA curve %s (only P-256 is supported)", k.Curve.Params().Name)
		}
		return algECDSAP256SHA256, nil
	default:
		return 0, fmt.Errorf("apksig: unsupported private key type %T", key)
	}
}

func signDigest(key crypto.Signer, signedData []byte) ([]byte, error) {
	sum := sha256.Sum256(signedData)
	switch k := key.(type) {
	case *rsa.PrivateKey:
		return rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	case *ecdsa.PrivateKey:
		return ecdsa.SignASN1(rand.Reader, k, sum[:])
	default:
		return nil, fmt.Errorf("apksig: unsupported private key type %T", key)
	}
}

func findZipSections(data []byte) (eocdOff, cdOff, cdSize int, err error) {
	if len(data) < eocdMinSize {
		return 0, 0, 0, errors.New("apksig: file too small to be a ZIP/APK")
	}
	searchStart := len(data) - eocdMinSize - eocdMaxComment
	if searchStart < 0 {
		searchStart = 0
	}
	found := -1
	for i := len(data) - eocdMinSize; i >= searchStart; i-- {
		if binary.LittleEndian.Uint32(data[i:i+4]) != eocdSignature {
			continue
		}
		commentLen := int(binary.LittleEndian.Uint16(data[i+eocdCommentLenField : i+eocdCommentLenField+2]))
		if i+eocdMinSize+commentLen == len(data) {
			found = i
			break
		}
	}
	if found < 0 {
		return 0, 0, 0, errors.New("apksig: ZIP End of Central Directory not found")
	}

	rawCDSize := binary.LittleEndian.Uint32(data[found+eocdCDSizeField : found+eocdCDSizeField+4])
	rawCDOff := binary.LittleEndian.Uint32(data[found+eocdCDOffsetField : found+eocdCDOffsetField+4])
	if rawCDSize == 0xFFFFFFFF || rawCDOff == 0xFFFFFFFF {
		return 0, 0, 0, errors.New("apksig: ZIP64 APKs are not supported")
	}
	if uint64(rawCDOff)+uint64(rawCDSize) != uint64(found) {
		return 0, 0, 0, fmt.Errorf("apksig: inconsistent central directory bounds (off=%d size=%d eocd=%d)", rawCDOff, rawCDSize, found)
	}
	return found, int(rawCDOff), int(rawCDSize), nil
}

func computeChunkedSHA256(sections ...[]byte) []byte {
	var chunkDigests bytes.Buffer
	var hdr [5]byte
	hdr[0] = 0xa5
	chunkCount := uint32(0)

	for _, sec := range sections {
		for off := 0; off < len(sec); off += digestChunkSize {
			end := off + digestChunkSize
			if end > len(sec) {
				end = len(sec)
			}
			chunk := sec[off:end]
			binary.LittleEndian.PutUint32(hdr[1:5], uint32(len(chunk)))
			h := sha256.New()
			h.Write(hdr[:])
			h.Write(chunk)
			chunkDigests.Write(h.Sum(nil))
			chunkCount++
		}
	}

	var topHdr [5]byte
	topHdr[0] = 0x5a
	binary.LittleEndian.PutUint32(topHdr[1:5], chunkCount)
	top := sha256.New()
	top.Write(topHdr[:])
	top.Write(chunkDigests.Bytes())
	return top.Sum(nil)
}

func buildSignedData(algID uint32, contentDigest, certDER []byte) []byte {
	var digestEntry bytes.Buffer
	writeU32(&digestEntry, algID)
	digestEntry.Write(lpBytes(contentDigest))

	var out bytes.Buffer
	out.Write(lpBytes(lpBytes(digestEntry.Bytes())))
	out.Write(lpBytes(lpBytes(certDER)))
	writeU32(&out, 0) // additional attributes
	return out.Bytes()
}

func buildSigner(signedData []byte, algID uint32, sigBytes, pubKeyDER []byte) []byte {
	var sigEntry bytes.Buffer
	writeU32(&sigEntry, algID)
	sigEntry.Write(lpBytes(sigBytes))

	var out bytes.Buffer
	out.Write(lpBytes(signedData))
	out.Write(lpBytes(lpBytes(sigEntry.Bytes())))
	out.Write(lpBytes(pubKeyDER))
	return out.Bytes()
}

func buildAPKSigningBlock(id uint32, value []byte) []byte {
	pairPayloadLen := uint64(4 + len(value))
	blockSize := pairPayloadLen + 8 + 8 + uint64(len(apkSigBlockMagic))

	var buf bytes.Buffer
	buf.Grow(int(8 + blockSize))
	writeU64(&buf, blockSize)
	writeU64(&buf, pairPayloadLen)
	writeU32(&buf, id)
	buf.Write(value)
	writeU64(&buf, blockSize)
	buf.WriteString(apkSigBlockMagic)
	return buf.Bytes()
}

func lpBytes(b []byte) []byte {
	var out bytes.Buffer
	writeU32(&out, uint32(len(b)))
	out.Write(b)
	return out.Bytes()
}

func writeU32(buf *bytes.Buffer, v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	buf.Write(b[:])
}

func writeU64(buf *bytes.Buffer, v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	buf.Write(b[:])
}
