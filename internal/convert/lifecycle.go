// SPDX-License-Identifier: AGPL-3.0-only

package convert

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
)

// sanitizeSourceLifecycleXML removes MinIO's internal ExpiryUpdatedAt element
// from a stored lifecycle configuration while preserving every other byte of
// the document. OpenStor's lifecycle contract has no internal expiry marker
// and its parser rejects unknown root children strictly.
func sanitizeSourceLifecycleXML(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out bytes.Buffer
	depth := 0
	seenRoot := false
	for {
		before := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("lifecycle XML: %w", err)
		}
		after := dec.InputOffset()
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				if seenRoot {
					return nil, errors.New("lifecycle XML: multiple root elements")
				}
				seenRoot = true
				if t.Name.Local != "LifecycleConfiguration" && t.Name.Local != "BucketLifecycleConfiguration" {
					return nil, fmt.Errorf("lifecycle XML: unexpected root <%s>", t.Name.Local)
				}
			}
			if depth == 1 && t.Name.Local == "ExpiryUpdatedAt" {
				nested := 0
				for {
					inner, err := dec.Token()
					if err != nil {
						return nil, fmt.Errorf("lifecycle XML ExpiryUpdatedAt: %w", err)
					}
					switch inner.(type) {
					case xml.StartElement:
						nested++
					case xml.EndElement:
						if nested == 0 {
							goto skipped
						}
						nested--
					}
				}
			skipped:
				continue
			}
			depth++
			out.Write(data[before:after])
		case xml.EndElement:
			depth--
			if depth < 0 {
				return nil, errors.New("lifecycle XML: unexpected closing element")
			}
			out.Write(data[before:after])
		default:
			if seenRoot {
				out.Write(data[before:after])
			} else if _, ok := t.(xml.ProcInst); ok {
				out.Write(data[before:after])
			}
		}
	}
	if !seenRoot || depth != 0 {
		return nil, errors.New("lifecycle XML: incomplete document")
	}
	return out.Bytes(), nil
}

// lifecycleXMLHasTransitions scans sanitized lifecycle XML and reports any
// transition element. The target contract validates the remaining rule model.
func lifecycleXMLHasTransitions(data []byte) (bool, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	sawRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, fmt.Errorf("lifecycle XML: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !sawRoot {
			sawRoot = true
			continue
		}
		switch start.Name.Local {
		case "Transition", "NoncurrentVersionTransition":
			return true, nil
		}
	}
	if !sawRoot {
		return false, errors.New("lifecycle XML: missing root")
	}
	return false, nil
}
