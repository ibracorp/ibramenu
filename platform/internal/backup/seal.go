package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"golang.org/x/crypto/argon2"
)

// A backup file is a short header and then the contents in encrypted pieces.
//
//	"IBRAMENU-BACKUP\n"  16 bytes
//	format              1 byte, always 1
//	Argon2id passes     4 bytes
//	Argon2id memory     4 bytes, in KiB
//	Argon2id threads    1 byte
//	salt                16 bytes
//	pieces              each: 4 bytes of length, then that many bytes
//
// Each piece is AES-256-GCM. Its nonce is the number of the piece and a mark
// on the last one, so pieces cannot be reordered, repeated or cut off at the
// end without notice. The header is checked with every piece.
const (
	magic      = "IBRAMENU-BACKUP\n"
	headerSize = len(magic) + 1 + 4 + 4 + 1 + saltSize
	saltSize   = 16
	pieceSize  = 64 << 10

	// What a new backup uses. A file carries its own settings, so these can
	// be raised later.
	argonTime    = 3
	argonMemory  = 64 << 10 // KiB
	argonThreads = 2
	// The most a file may ask for, so a made-up file cannot use up the memory.
	maxArgonTime   = 16
	maxArgonMemory = 1 << 20 // KiB
)

// These errors are written for the person who restores.
var (
	ErrNotABackup      = errors.New("That file isn't an IBRAMENU backup.")
	ErrWrongPassphrase = errors.New("Incorrect backup password, or the file is damaged.")
	ErrDamaged         = errors.New("The backup file is damaged or incomplete.")
)

// deriving lets one key be worked out at a time, because each needs a lot of memory.
var deriving sync.Mutex

func deriveKey(passphrase string, salt []byte, time, memory uint32, threads uint8) (cipher.AEAD, error) {
	deriving.Lock()
	key := argon2.IDKey([]byte(passphrase), salt, time, memory, threads, 32)
	deriving.Unlock()
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonce(number uint64, last bool) []byte {
	n := make([]byte, 12)
	binary.BigEndian.PutUint64(n, number)
	if last {
		n[11] = 1
	}
	return n
}

type sealer struct {
	to     io.Writer
	aead   cipher.AEAD
	header []byte
	buffer []byte
	number uint64
}

// seal returns a writer that encrypts what is written to it with the
// passphrase. Close writes the last piece; without it the file is incomplete.
func seal(to io.Writer, passphrase string) (io.WriteCloser, error) {
	header := make([]byte, 0, headerSize)
	header = append(header, magic...)
	header = append(header, 1)
	header = binary.BigEndian.AppendUint32(header, argonTime)
	header = binary.BigEndian.AppendUint32(header, argonMemory)
	header = append(header, argonThreads)
	salt := make([]byte, saltSize)
	rand.Read(salt) // never fails; Go stops the program if there is no randomness
	header = append(header, salt...)
	aead, err := deriveKey(passphrase, salt, argonTime, argonMemory, argonThreads)
	if err != nil {
		return nil, err
	}
	if _, err := to.Write(header); err != nil {
		return nil, err
	}
	return &sealer{to: to, aead: aead, header: header, buffer: make([]byte, 0, pieceSize)}, nil
}

func (s *sealer) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		// A full piece waits until more comes, so that the last piece can be marked.
		if len(s.buffer) == pieceSize {
			if err := s.flush(false); err != nil {
				return written, err
			}
		}
		n := copy(s.buffer[len(s.buffer):pieceSize], p)
		s.buffer = s.buffer[:len(s.buffer)+n]
		p = p[n:]
		written += n
	}
	return written, nil
}

func (s *sealer) Close() error { return s.flush(true) }

func (s *sealer) flush(last bool) error {
	piece := s.aead.Seal(nil, nonce(s.number, last), s.buffer, s.header)
	s.number++
	s.buffer = s.buffer[:0]
	if err := binary.Write(s.to, binary.BigEndian, uint32(len(piece))); err != nil {
		return err
	}
	_, err := s.to.Write(piece)
	return err
}

type opener struct {
	from   io.Reader
	aead   cipher.AEAD
	header []byte
	rest   []byte
	number uint64
	done   bool
}

// open returns a reader of what seal encrypted. A wrong passphrase shows at
// the first read.
func open(from io.Reader, passphrase string) (io.Reader, error) {
	header := make([]byte, headerSize)
	if _, err := io.ReadFull(from, header); err != nil || !bytes.HasPrefix(header, []byte(magic)) || header[len(magic)] != 1 {
		return nil, ErrNotABackup
	}
	at := len(magic) + 1
	time := binary.BigEndian.Uint32(header[at:])
	memory := binary.BigEndian.Uint32(header[at+4:])
	threads := header[at+8]
	if time == 0 || time > maxArgonTime || memory < 8 || memory > maxArgonMemory || threads == 0 || threads > 16 {
		return nil, ErrNotABackup
	}
	aead, err := deriveKey(passphrase, header[at+9:], time, memory, threads)
	if err != nil {
		return nil, err
	}
	return &opener{from: from, aead: aead, header: header}, nil
}

func (o *opener) Read(p []byte) (int, error) {
	for len(o.rest) == 0 {
		if o.done {
			// Nothing may follow the last piece.
			if n, _ := o.from.Read(make([]byte, 1)); n != 0 {
				return 0, ErrDamaged
			}
			return 0, io.EOF
		}
		var size uint32
		if err := binary.Read(o.from, binary.BigEndian, &size); err != nil {
			return 0, o.readFailed(err)
		}
		if int(size) > pieceSize+o.aead.Overhead() {
			return 0, o.damaged()
		}
		piece := make([]byte, size)
		if _, err := io.ReadFull(o.from, piece); err != nil {
			return 0, o.readFailed(err)
		}
		// The last piece is the one that opens with the mark.
		plain, err := o.aead.Open(nil, nonce(o.number, false), piece, o.header)
		if err != nil {
			if plain, err = o.aead.Open(nil, nonce(o.number, true), piece, o.header); err != nil {
				return 0, o.damaged()
			}
			o.done = true
		}
		o.number++
		o.rest = plain
	}
	n := copy(p, o.rest)
	o.rest = o.rest[n:]
	return n, nil
}

// readFailed tells a file that ends too early from a connection that broke.
func (o *opener) readFailed(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return o.damaged()
	}
	return err
}

// damaged tells a wrong passphrase, which fails at the first piece, from a
// file that broke later.
func (o *opener) damaged() error {
	if o.number == 0 {
		return ErrWrongPassphrase
	}
	return ErrDamaged
}
