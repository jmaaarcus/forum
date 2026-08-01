package storage

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/jmaaarcus/forum/internal/database"
	"github.com/jmaaarcus/forum/internal/models"
	"github.com/pborman/uuid"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const BucketName = "forum_uploads"

const (
	DefaultMaxFileBytes  = int64(20 * 1024 * 1024)
	DefaultMaxTotalBytes = int64(200 * 1024 * 1024)
	DefaultMaxFiles      = 10
)

var ErrInvalidFile = errors.New("invalid attachment")

var allowedPurposes = map[string]struct{}{
	"question":       {},
	"answer":         {},
	"message":        {},
	"profile-avatar": {},
	"profile-cover":  {},
}

type FileMetadata struct {
	OwnerID     uuid.UUID `bson:"owner_id"`
	Purpose     string    `bson:"purpose"`
	ContentType string    `bson:"content_type"`
	Kind        string    `bson:"kind"`
	Size        int64     `bson:"size"`
	CreatedAt   time.Time `bson:"created_at"`
}

type GridFile struct {
	ID       bson.ObjectID `bson:"_id"`
	Filename string        `bson:"filename"`
	Length   int64         `bson:"length"`
	Metadata FileMetadata  `bson:"metadata"`
}

func Bucket(db *database.DB) *mongo.GridFSBucket {
	return db.Database.GridFSBucket(options.GridFSBucket().SetName(BucketName))
}

func sanitizeFilename(raw string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := path.Base(raw)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0 || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." {
		name = "attachment"
	}
	const maxRunes = 180
	runes := []rune(name)
	if len(runes) > maxRunes {
		ext := filepath.Ext(name)
		baseLimit := maxRunes - len([]rune(ext))
		if baseLimit < 1 {
			baseLimit = maxRunes
			ext = ""
		}
		name = string(runes[:baseLimit]) + ext
	}
	return name
}

func validateDOCX(file multipart.File, size int64) error {
	readerAt, ok := file.(io.ReaderAt)
	if !ok {
		return fmt.Errorf("%w: unable to inspect DOCX structure", ErrInvalidFile)
	}
	zr, err := zip.NewReader(readerAt, size)
	if err != nil {
		return fmt.Errorf("%w: malformed DOCX archive", ErrInvalidFile)
	}
	var contentTypes, document bool
	for _, entry := range zr.File {
		switch entry.Name {
		case "[Content_Types].xml":
			contentTypes = true
		case "word/document.xml":
			document = true
		}
		if contentTypes && document {
			return nil
		}
	}
	return fmt.Errorf("%w: archive is not a Word DOCX document", ErrInvalidFile)
}

func classify(header *multipart.FileHeader) (contentType, kind string, err error) {
	name := sanitizeFilename(header.Filename)
	ext := strings.ToLower(filepath.Ext(name))
	file, openErr := header.Open()
	if openErr != nil {
		return "", "", openErr
	}
	defer file.Close()

	buffer := make([]byte, 512)
	n, readErr := file.Read(buffer)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return "", "", readErr
	}
	detected := http.DetectContentType(buffer[:n])
	declared := strings.ToLower(strings.TrimSpace(header.Header.Get("Content-Type")))

	switch ext {
	case ".jpg", ".jpeg":
		if detected != "image/jpeg" {
			return "", "", fmt.Errorf("%w: %s is not a JPEG image", ErrInvalidFile, name)
		}
		return "image/jpeg", "image", nil
	case ".png":
		if detected != "image/png" {
			return "", "", fmt.Errorf("%w: %s is not a PNG image", ErrInvalidFile, name)
		}
		return "image/png", "image", nil
	case ".gif":
		if detected != "image/gif" {
			return "", "", fmt.Errorf("%w: %s is not a GIF image", ErrInvalidFile, name)
		}
		return "image/gif", "image", nil
	case ".webp":
		if detected != "image/webp" {
			return "", "", fmt.Errorf("%w: %s is not a WebP image", ErrInvalidFile, name)
		}
		return "image/webp", "image", nil
	case ".pdf":
		if detected != "application/pdf" {
			return "", "", fmt.Errorf("%w: %s is not a PDF", ErrInvalidFile, name)
		}
		return "application/pdf", "document", nil
	case ".docx":
		if detected != "application/zip" && declared != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
			return "", "", fmt.Errorf("%w: %s is not a DOCX document", ErrInvalidFile, name)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", "", err
		}
		if err := validateDOCX(file, header.Size); err != nil {
			return "", "", err
		}
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "document", nil
	case ".tex":
		if !strings.HasPrefix(detected, "text/plain") && declared != "application/x-tex" && declared != "text/x-tex" && declared != "application/octet-stream" {
			return "", "", fmt.Errorf("%w: %s is not a TeX source file", ErrInvalidFile, name)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return "", "", err
		}
		content, err := io.ReadAll(io.LimitReader(file, DefaultMaxFileBytes+1))
		if err != nil {
			return "", "", err
		}
		if int64(len(content)) > DefaultMaxFileBytes || strings.IndexByte(string(content), 0) >= 0 {
			return "", "", fmt.Errorf("%w: %s contains binary or oversized data", ErrInvalidFile, name)
		}
		return "application/x-tex", "source", nil
	default:
		return "", "", fmt.Errorf("%w: only JPG, PNG, GIF, WebP, PDF, DOCX, and TEX files are allowed", ErrInvalidFile)
	}
}

func SaveFiles(ctx context.Context, db *database.DB, ownerID uuid.UUID, purpose string, headers []*multipart.FileHeader, maxFiles int, maxBytes int64) ([]models.Attachment, error) {
	if _, ok := allowedPurposes[purpose]; !ok {
		return nil, fmt.Errorf("%w: invalid upload purpose", ErrInvalidFile)
	}
	if ownerID == nil {
		return nil, fmt.Errorf("%w: upload owner is required", ErrInvalidFile)
	}
	if maxFiles < 0 || maxFiles > DefaultMaxFiles {
		maxFiles = DefaultMaxFiles
	}
	if maxBytes <= 0 || maxBytes > DefaultMaxFileBytes {
		maxBytes = DefaultMaxFileBytes
	}
	if len(headers) > maxFiles {
		return nil, fmt.Errorf("%w: too many attachments; maximum is %d", ErrInvalidFile, maxFiles)
	}

	var totalBytes int64
	for _, header := range headers {
		if header == nil || header.Size <= 0 {
			return nil, fmt.Errorf("%w: attachment is empty", ErrInvalidFile)
		}
		if header.Size > maxBytes {
			return nil, fmt.Errorf("%w: attachment %s exceeds the %d MB limit", ErrInvalidFile, sanitizeFilename(header.Filename), maxBytes/(1024*1024))
		}
		totalBytes += header.Size
		if totalBytes > DefaultMaxTotalBytes {
			return nil, fmt.Errorf("%w: attachments exceed the %d MB total limit", ErrInvalidFile, DefaultMaxTotalBytes/(1024*1024))
		}
	}

	attachments := make([]models.Attachment, 0, len(headers))
	bucket := Bucket(db)
	for _, header := range headers {
		contentType, kind, err := classify(header)
		if err != nil {
			DeleteAttachments(ctx, db, attachments)
			return nil, err
		}
		file, err := header.Open()
		if err != nil {
			DeleteAttachments(ctx, db, attachments)
			return nil, err
		}
		name := sanitizeFilename(header.Filename)
		now := time.Now().UTC()
		metadata := FileMetadata{OwnerID: ownerID, Purpose: purpose, ContentType: contentType, Kind: kind, Size: header.Size, CreatedAt: now}
		objectID, uploadErr := bucket.UploadFromStream(ctx, name, io.LimitReader(file, maxBytes+1), options.GridFSUpload().SetMetadata(metadata))
		_ = file.Close()
		if uploadErr != nil {
			DeleteAttachments(ctx, db, attachments)
			return nil, uploadErr
		}
		attachments = append(attachments, models.Attachment{ID: objectID.Hex(), Name: name, ContentType: contentType, Size: header.Size, Kind: kind, CreatedAt: now})
	}
	return attachments, nil
}

func FindFile(ctx context.Context, db *database.DB, id string) (GridFile, error) {
	var result GridFile
	objectID, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return result, mongo.ErrNoDocuments
	}
	err = Bucket(db).GetFilesCollection().FindOne(ctx, bson.M{"_id": objectID}).Decode(&result)
	return result, err
}

func DeleteAttachments(ctx context.Context, db *database.DB, attachments []models.Attachment) error {
	bucket := Bucket(db)
	var deleteErr error
	for _, attachment := range attachments {
		objectID, err := bson.ObjectIDFromHex(attachment.ID)
		if err != nil {
			deleteErr = errors.Join(deleteErr, fmt.Errorf("attachment %q has an invalid object ID: %w", attachment.ID, err))
			continue
		}
		if err := bucket.Delete(ctx, objectID); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			deleteErr = errors.Join(deleteErr, fmt.Errorf("delete attachment %s: %w", attachment.ID, err))
		}
	}
	return deleteErr
}
