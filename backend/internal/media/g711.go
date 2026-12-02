package media

const (
	payloadPCMU = 0
	payloadPCMA = 8
	payloadDTMF = 101

	muLawSilence = 0xff
	alawSilence  = 0xd5
)

var (
	segUend = []int{0x3f, 0x7f, 0xff, 0x1ff, 0x3ff, 0x7ff, 0xfff, 0x1fff}
	segAend = []int{0x1f, 0x3f, 0x7f, 0xff, 0x1ff, 0x3ff, 0x7ff, 0xfff}
)

func segment(value int, table []int) int {
	for i, end := range table {
		if value <= end {
			return i
		}
	}
	return len(table)
}

// linearToMuLaw converts one 16-bit PCM sample to G.711 mu-law.
func linearToMuLaw(sample int16) byte {
	const bias = 0x84
	const clip = 8159 // 32635 >> 2

	pcm := int(sample) >> 2
	mask := 0xff
	if pcm < 0 {
		pcm = -pcm
		mask = 0x7f
	}
	if pcm > clip {
		pcm = clip
	}
	pcm += bias >> 2

	seg := segment(pcm, segUend)
	if seg >= 8 {
		return byte(0x7f ^ mask)
	}
	uval := (seg << 4) | ((pcm >> (seg + 1)) & 0x0f)
	return byte(uval ^ mask)
}

func muLawToLinear(value byte) int16 {
	const bias = 0x84
	v := int(value) ^ 0xff
	t := ((v & 0x0f) << 3) + bias
	t <<= (v & 0x70) >> 4
	if v&0x80 != 0 {
		return int16(bias - t)
	}
	return int16(t - bias)
}

func linearToALaw(sample int16) byte {
	const (
		quantMask = 0x0f
		segShift  = 4
		segMask   = 0x70
		signBit   = 0x80
	)

	pcm := int(sample) >> 3
	mask := 0xd5
	if pcm < 0 {
		pcm = -pcm - 1
		mask = 0x55
	}

	seg := segment(pcm, segAend)
	if seg >= 8 {
		return byte(0x7f ^ mask)
	}
	aval := seg << segShift
	if seg < 2 {
		aval |= (pcm >> 1) & quantMask
	} else {
		aval |= (pcm >> seg) & quantMask
	}
	return byte(aval ^ mask)
}

func aLawToLinear(value byte) int16 {
	const (
		quantMask = 0x0f
		segShift  = 4
		segMask   = 0x70
		signBit   = 0x80
	)

	v := int(value) ^ 0x55
	t := (v & quantMask) << 4
	seg := (v & segMask) >> segShift
	switch seg {
	case 0:
		t += 8
	case 1:
		t += 0x108
	default:
		t += 0x108
		t <<= seg - 1
	}
	if v&signBit != 0 {
		return int16(t)
	}
	return int16(-t)
}

func decodeFrame(payloadType uint8, payload []byte) []int16 {
	out := make([]int16, len(payload))
	switch payloadType {
	case payloadPCMA:
		for i, b := range payload {
			out[i] = aLawToLinear(b)
		}
	default:
		for i, b := range payload {
			out[i] = muLawToLinear(b)
		}
	}
	return out
}

func encodeFrame(payloadType uint8, pcm []int16) []byte {
	out := make([]byte, len(pcm))
	switch payloadType {
	case payloadPCMA:
		for i, s := range pcm {
			out[i] = linearToALaw(s)
		}
	default:
		for i, s := range pcm {
			out[i] = linearToMuLaw(s)
		}
	}
	return out
}

func pcmaToMuLaw(payload []byte) []byte {
	out := make([]byte, len(payload))
	for i, b := range payload {
		out[i] = linearToMuLaw(aLawToLinear(b))
	}
	return out
}

func muLawToPCMA(payload []byte) []byte {
	out := make([]byte, len(payload))
	for i, b := range payload {
		out[i] = linearToALaw(muLawToLinear(b))
	}
	return out
}

func toMuLaw(payloadType uint8, payload []byte) []byte {
	if payloadType == payloadPCMA {
		return pcmaToMuLaw(payload)
	}
	return payload
}

func silenceFrame(payloadType uint8) []byte {
	b := byte(muLawSilence)
	if payloadType == payloadPCMA {
		b = alawSilence
	}
	return []byte{b}
}
