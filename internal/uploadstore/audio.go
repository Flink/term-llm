package uploadstore

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"strings"

	"github.com/term-llm/term-llm/internal/appdata"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/llm/filemime"
)

// StoreAudioPart stages an explicitly attached recording in the same immutable
// original store as input_upload, not in the transient CLI scratch files.
func StoreAudioPart(ctx context.Context, filename, mediaType string, raw []byte) (core.Part, error) {
	if len(raw) > MaxAttachmentBytes {
		return core.Part{}, ErrUploadTooLarge
	}
	mediaType = NormalizeAudioMediaType(filename, mediaType, raw)
	if core.AudioMediaType(mediaType) == "" {
		return core.Part{}, fmt.Errorf("%w: expected a recording", ErrInvalidUpload)
	}
	// Prepare before publishing so a cancelled upload leaves no orphan.
	duration, prepErr, err := prepareAudioReference(ctx, mediaType, raw)
	if err != nil {
		return core.Part{}, err
	}
	ref, err := StoreReference(ctx, filename, mediaType, bytes.NewReader(raw), NormalizeAudioMediaType)
	if err != nil {
		return core.Part{}, err
	}
	dataDir, err := appdata.GetDataDir()
	if err != nil {
		return core.Part{}, err
	}
	return audioReferencePart(ref, filepath.Join(dataDir, "uploads", ref.UploadID), duration, prepErr), nil
}

// AudioReferencePart builds a recording from verified original upload metadata
// and bytes. A recording that cannot be prepared locally (for example because
// ffmpeg is missing) is still attached as a reference to the saved original.
func AudioReferencePart(ctx context.Context, ref Reference, path string, raw []byte) (core.Part, error) {
	if core.AudioMediaType(ref.MediaType) == "" {
		return core.Part{}, fmt.Errorf("%w: expected a recording", ErrInvalidUpload)
	}
	duration, prepErr, err := prepareAudioReference(ctx, ref.MediaType, raw)
	if err != nil {
		return core.Part{}, err
	}
	return audioReferencePart(ref, path, duration, prepErr), nil
}

// prepareAudioReference returns the recording duration, or the reason it could
// not be prepared. Only cancellation is returned as a hard error.
func prepareAudioReference(ctx context.Context, mediaType string, raw []byte) (int64, error, error) {
	_, duration, err := core.PrepareAudio(ctx, mediaType, raw, core.MaxInputAudioBytes)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return 0, nil, ctxErr
	}
	return duration, err, nil
}

func audioReferencePart(ref Reference, path string, duration int64, prepErr error) core.Part {
	text := fmt.Sprintf("[Audio attachment: %q] %s", ref.Filename, core.AudioUnsupportedNotice)
	if prepErr != nil {
		duration, text = 0, core.AudioReferenceNotice(ref.Filename, path, prepErr)
	}
	return core.Part{
		Type: core.PartFile, FilePath: path, Text: text,
		FileData: &core.ToolFileData{MediaType: core.AudioMediaType(ref.MediaType), Filename: ref.Filename, SizeBytes: ref.SizeBytes, DurationMS: duration, UploadID: ref.UploadID},
	}
}

// NormalizeAudioMediaType classifies audio separately from document MIME policy.
func NormalizeAudioMediaType(filename, mediaType string, raw []byte) string {
	if core.HasWAVHeader(raw) {
		return core.WAVMediaType
	}
	if audio := core.AudioMediaType(mediaType); audio != "" {
		return audio
	}
	extension := strings.ToLower(filepath.Ext(filename))
	mt := filemime.NormalizeMediaType(mediaType)
	if (mt == "video/webm" || extension == ".webm") && core.IsAudioOnlyWebM(raw) {
		return "audio/webm"
	}
	// These extensions remain audio even if browser/OS MIME tables are absent
	// or report video/mp4 for an M4A. Generic WebM requires audio-only tracks.
	switch extension {
	case ".wav", ".wave":
		return core.WAVMediaType
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg", ".oga", ".opus":
		if mt != "video/ogg" {
			return "audio/ogg"
		}
	}

	if mt == "" || mt == "application/octet-stream" {
		return core.AudioMediaType(mime.TypeByExtension(extension))
	}
	return ""
}
