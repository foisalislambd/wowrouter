package exec

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// DeepSeekHashV1 is SHA3-256's sponge with KECCAK-p[1600,23]: the last 23
// rounds, round indices 1 through 23. OmniRoute's open-sse/lib/deepseek-pow-hash.js
// documents the construction (MIT). The known vector is deepSeekHashV1("s_0_0").

const (
	powRate          = 136
	powDomain        = 0x06
	powOutput        = 32
	powRounds        = 23
	powLaneMask      = uint64(0xffffffffffffffff)
	maxPowDifficulty = 250_000
)

var powRotation = [25]int{
	0, 1, 62, 28, 27, 36, 44, 6, 55, 20, 3, 10, 43, 25, 39, 41, 45, 15, 21, 8, 18, 2, 61, 56, 14,
}

var powRoundConstants = [24]uint64{
	0x0000000000000001, 0x0000000000008082, 0x800000000000808a, 0x8000000080008000,
	0x000000000000808b, 0x0000000080000001, 0x8000000080008081, 0x8000000000008009,
	0x000000000000008a, 0x0000000000000088, 0x0000000080008009, 0x000000008000000a,
	0x000000008000808b, 0x800000000000008b, 0x8000000000008089, 0x8000000000008003,
	0x8000000000008002, 0x8000000000000080, 0x000000000000800a, 0x800000008000000a,
	0x8000000080008081, 0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
}

func rotateLeft64(value uint64, amount int) uint64 {
	if amount == 0 {
		return value
	}
	return ((value << uint(amount)) | (value >> uint(64-amount))) & powLaneMask
}

func keccakP(state *[25]uint64, roundCount int) {
	var column [5]uint64
	var mix [5]uint64
	var rho [25]uint64
	first := len(powRoundConstants) - roundCount
	for round := first; round < len(powRoundConstants); round++ {
		for x := 0; x < 5; x++ {
			column[x] = state[x] ^ state[x+5] ^ state[x+10] ^ state[x+15] ^ state[x+20]
		}
		for x := 0; x < 5; x++ {
			mix[x] = column[(x+4)%5] ^ rotateLeft64(column[(x+1)%5], 1)
		}
		for y := 0; y < 5; y++ {
			for x := 0; x < 5; x++ {
				state[x+5*y] ^= mix[x]
			}
		}
		for y := 0; y < 5; y++ {
			for x := 0; x < 5; x++ {
				lane := x + 5*y
				dx := y
				dy := (2*x + 3*y) % 5
				rho[dx+5*dy] = rotateLeft64(state[lane], powRotation[lane])
			}
		}
		for y := 0; y < 5; y++ {
			row := 5 * y
			for x := 0; x < 5; x++ {
				state[x+row] = rho[x+row] ^ (^rho[((x+1)%5)+row] & powLaneMask & rho[((x+2)%5)+row])
			}
		}
		state[0] ^= powRoundConstants[round]
	}
}

func absorb(state *[25]uint64, block []byte) {
	for index := 0; index < len(block) && index < powRate; index++ {
		lane := index / 8
		shift := uint((index % 8) * 8)
		state[lane] ^= uint64(block[index]) << shift
	}
	keccakP(state, powRounds)
}

func deepSeekHashV1(input string) string {
	bytes := []byte(input)
	var state [25]uint64
	offset := 0
	for offset+powRate <= len(bytes) {
		absorb(&state, bytes[offset:offset+powRate])
		offset += powRate
	}
	final := make([]byte, powRate)
	copy(final, bytes[offset:])
	final[len(bytes)-offset] ^= powDomain
	final[powRate-1] ^= 0x80
	absorb(&state, final)
	out := make([]byte, powOutput)
	for index := 0; index < powOutput; index++ {
		lane := index / 8
		shift := uint((index % 8) * 8)
		out[index] = byte((state[lane] >> shift) & 0xff)
	}
	return hex.EncodeToString(out)
}

func solveDeepSeekPow(salt string, expireAt int64, challenge string, difficulty int) (int, error) {
	challenge = strings.ToLower(strings.TrimSpace(challenge))
	if len(challenge) != 64 {
		return 0, fmt.Errorf("deepseek proof challenge is not a 64-character digest")
	}
	if difficulty < 1 || difficulty > maxPowDifficulty {
		return 0, fmt.Errorf("deepseek proof difficulty must be from 1 to %d", maxPowDifficulty)
	}
	prefix := salt + "_" + strconv.FormatInt(expireAt, 10) + "_"
	for nonce := 0; nonce < difficulty; nonce++ {
		if deepSeekHashV1(prefix+strconv.Itoa(nonce)) == challenge {
			return nonce, nil
		}
	}
	return 0, fmt.Errorf("deepseek proof was not solved")
}

func powAnswer(algorithm, challenge, salt, signature, target string, expireAt int64, answer int) string {
	payload := fmt.Sprintf(`{"algorithm":%q,"challenge":%q,"salt":%q,"answer":%d,"signature":%q,"target_path":%q}`,
		algorithm, challenge, salt, answer, signature, target)
	return base64.StdEncoding.EncodeToString([]byte(payload))
}
