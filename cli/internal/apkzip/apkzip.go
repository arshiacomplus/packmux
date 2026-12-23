package apkzip

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"strings"
)

const (
	alignDefault = 4
	alignPage    = 4096
)

type Entry struct {
	Name  string
	Data  []byte
	Store bool
	Align int
}

type posTracker struct {
	pos int64
}

func (p *posTracker) record(hdr *zip.FileHeader) {
	p.pos += 30 + int64(len(hdr.Name)) + int64(len(hdr.Extra)) + int64(hdr.CompressedSize64)
}

// Repackage copies templateAPK into outputAPK, dropping old v1 signatures,
// applying replacements/extra entries, and aligning stored entries (4-byte for
// resources.arsc/.png, 4096-byte page alignment for lib/*/*.so).
func Repackage(templateAPK, outputAPK string, replacements map[string][]byte, extras []Entry) error {
	zr, err := zip.OpenReader(templateAPK)
	if err != nil {
		return fmt.Errorf("open template APK %s: %w", templateAPK, err)
	}
	defer zr.Close()

	out, err := os.OpenFile(outputAPK, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create output APK %s: %w", outputAPK, err)
	}
	pt := &posTracker{}
	zw := zip.NewWriter(out)

	extraByName := make(map[string]Entry, len(extras))
	for _, e := range extras {
		extraByName[e.Name] = e
	}
	written := make(map[string]bool, len(zr.File)+len(extras))

	for _, f := range zr.File {
		name := f.Name
		if shouldSkipSignature(name) {
			continue
		}
		if _, isExtra := extraByName[name]; isExtra {
			continue
		}
		if data, ok := replacements[name]; ok {
			store, align := entryLayout(name, f.Method == zip.Store)
			if err := writeEntry(zw, pt, name, data, store, align); err != nil {
				out.Close()
				return err
			}
			written[name] = true
			continue
		}
		if err := copyTemplateEntry(zw, pt, f); err != nil {
			out.Close()
			return err
		}
		written[name] = true
	}

	for name, data := range replacements {
		if written[name] {
			continue
		}
		store, align := entryLayout(name, false)
		if err := writeEntry(zw, pt, name, data, store, align); err != nil {
			out.Close()
			return err
		}
		written[name] = true
	}

	for _, e := range extras {
		store, align := entryLayout(e.Name, e.Store)
		if e.Align > align {
			align = e.Align
		}
		if err := writeEntry(zw, pt, e.Name, e.Data, store, align); err != nil {
			out.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		out.Close()
		return fmt.Errorf("finalize APK zip: %w", err)
	}
	return out.Close()
}

func shouldSkipSignature(name string) bool {
	if !strings.HasPrefix(name, "META-INF/") {
		return false
	}
	base := strings.ToUpper(path.Base(name))
	if base == "MANIFEST.MF" {
		return true
	}
	for _, ext := range []string{".SF", ".RSA", ".DSA", ".EC"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return false
}

func entryLayout(name string, defaultStore bool) (store bool, align int) {
	if name == "resources.arsc" {
		return true, alignDefault
	}
	if strings.HasPrefix(name, "lib/") && strings.HasSuffix(name, ".so") {
		return true, alignPage
	}
	if strings.HasSuffix(strings.ToLower(name), ".png") {
		return true, alignDefault
	}
	if defaultStore {
		return true, alignDefault
	}
	return false, 0
}

func copyTemplateEntry(zw *zip.Writer, pt *posTracker, f *zip.File) error {
	store, align := entryLayout(f.Name, f.Method == zip.Store)

	// Re-store lib/*/*.so uncompressed + 4096-byte aligned even if template deflated it.
	if store && f.Method != zip.Store {
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("open template entry %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return fmt.Errorf("read template entry %s: %w", f.Name, err)
		}
		return writeEntry(zw, pt, f.Name, data, true, align)
	}

	raw, err := f.OpenRaw()
	if err != nil {
		return fmt.Errorf("open raw template entry %s: %w", f.Name, err)
	}
	hdr := zip.FileHeader{
		Name:               f.Name,
		Method:             f.Method,
		Flags:              f.Flags &^ 0x8, // clear data descriptor bit; sizes and CRC are known
		CRC32:              f.CRC32,
		CompressedSize64:   f.CompressedSize64,
		UncompressedSize64: f.UncompressedSize64,
		Modified:           f.Modified,
	}
	if hdr.Method == zip.Store && align > 0 {
		hdr.Extra = alignExtra(pt.pos, len(hdr.Name), align)
	}
	w, err := zw.CreateRaw(&hdr)
	if err != nil {
		return fmt.Errorf("create raw entry %s: %w", f.Name, err)
	}
	if _, err := io.Copy(w, raw); err != nil {
		return fmt.Errorf("copy raw entry %s: %w", f.Name, err)
	}
	pt.record(&hdr)
	return nil
}

func writeEntry(zw *zip.Writer, pt *posTracker, name string, data []byte, store bool, align int) error {
	if store {
		hdr := zip.FileHeader{
			Name:               name,
			Method:             zip.Store,
			CRC32:              crc32.ChecksumIEEE(data),
			CompressedSize64:   uint64(len(data)),
			UncompressedSize64: uint64(len(data)),
		}
		if align > 0 {
			hdr.Extra = alignExtra(pt.pos, len(name), align)
		}
		w, err := zw.CreateRaw(&hdr)
		if err != nil {
			return fmt.Errorf("create stored entry %s: %w", name, err)
		}
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("write stored entry %s: %w", name, err)
		}
		pt.record(&hdr)
		return nil
	}

	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		return fmt.Errorf("flate writer %s: %w", name, err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("compress entry %s: %w", name, err)
	}
	if err := fw.Close(); err != nil {
		return fmt.Errorf("close flate writer %s: %w", name, err)
	}

	hdr := zip.FileHeader{
		Name:               name,
		Method:             zip.Deflate,
		CRC32:              crc32.ChecksumIEEE(data),
		CompressedSize64:   uint64(buf.Len()),
		UncompressedSize64: uint64(len(data)),
	}
	w, err := zw.CreateRaw(&hdr)
	if err != nil {
		return fmt.Errorf("create deflated entry %s: %w", name, err)
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("write deflated entry %s: %w", name, err)
	}
	pt.record(&hdr)
	return nil
}

func alignExtra(localHeaderOffset int64, nameLen int, align int) []byte {
	dataOff := localHeaderOffset + 30 + int64(nameLen)
	rem := int(dataOff % int64(align))
	if rem == 0 {
		return nil
	}
	return make([]byte, align-rem)
}
