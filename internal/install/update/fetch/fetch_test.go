package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestAmbiguousOrTruncatedArchive(t *testing.T) {
	for _, names := range [][]string{{"marshal", "marshal"}, {"a/../marshal"}, {"marshal"}} {
		var data bytes.Buffer
		gz := gzip.NewWriter(&data)
		tw := tar.NewWriter(gz)
		for _, name := range names {
			if err := tw.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0755}); err != nil {
				t.Fatal(err)
			}
			tw.Write([]byte("x"))
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if len(names) == 1 && names[0] == "marshal" {
			data.Truncate(data.Len() - 1)
		}
		if _, err := unpack(data.Bytes()); err == nil {
			t.Error("accepted damaged or ambiguous archive", names)
		}
	}
	if checksumOf("one marshal\ntwo *marshal", "marshal") != "" {
		t.Error("accepted conflicting checksums")
	}
}
