package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/oauth2/google"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"

	"excentrico-tools-go/internal/debug"
)

type GoogleDriveService struct {
	service *drive.Service
	// clientEmail is the service account's e-mail (empty for other
	// credential types); spreadsheets and folders must be shared with it.
	clientEmail string
}

// ClientEmail returns the service account e-mail the spreadsheet and the
// films' Drive folders must be shared with (empty when the credentials are
// not a service account).
func (s *GoogleDriveService) ClientEmail() string {
	return s.clientEmail
}

func NewGoogleDriveService(ctx context.Context, credentialsPath string) (*GoogleDriveService, error) {

	data, err := os.ReadFile(credentialsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read credentials file: %v", err)
	}
	credentials, err := google.CredentialsFromJSON(ctx, data, drive.DriveScope)
	if err != nil {
		return nil, fmt.Errorf("failed to load credentials: %v", err)
	}

	service, err := drive.NewService(ctx, option.WithCredentials(credentials))
	if err != nil {
		return nil, fmt.Errorf("failed to create drive service: %v", err)
	}

	var account struct {
		ClientEmail string `json:"client_email"`
	}
	_ = json.Unmarshal(data, &account) // already validated by CredentialsFromJSON

	return &GoogleDriveService{
		service:     service,
		clientEmail: account.ClientEmail,
	}, nil
}

func (s *GoogleDriveService) DownloadFile(ctx context.Context, fileID, destinationPath string) error {
	resp, err := s.service.Files.Get(fileID).SupportsAllDrives(true).Context(ctx).Download()
	if err != nil {
		return fmt.Errorf("failed to download file: %w", err)
	}
	defer resp.Body.Close()

	dir := filepath.Dir(destinationPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory: %v", err)
	}

	dst, err := os.Create(destinationPath)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %v", err)
	}
	defer dst.Close()

	_, err = io.Copy(dst, resp.Body)
	if err != nil {
		return fmt.Errorf("failed to copy file content: %v", err)
	}

	debug.Printf("Downloaded file to: %s", destinationPath)
	return nil
}

// GetFileMetadata fetches metadata (id, name, mimeType) for a given file ID.
// It returns a 404 googleapi.Error when the file does not exist or is not
// shared with the service account.
func (s *GoogleDriveService) GetFileMetadata(ctx context.Context, fileID string) (*drive.File, error) {
	file, err := s.service.Files.Get(fileID).Fields("id, name, mimeType").SupportsAllDrives(true).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("failed to get file metadata: %w", err)
	}

	return file, nil
}

// DownloadFileBytes downloads the raw content of a file into memory.
func (s *GoogleDriveService) DownloadFileBytes(ctx context.Context, fileID string) ([]byte, error) {
	resp, err := s.service.Files.Get(fileID).SupportsAllDrives(true).Context(ctx).Download()
	if err != nil {
		return nil, fmt.Errorf("failed to download file: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read file content: %v", err)
	}

	return data, nil
}

// ListFiles returns every non-trashed file directly inside folderID,
// following nextPageToken (the API returns at most one page per call).
// Folders on shared drives are included. Note that a folder the service
// account cannot see yields an empty list, not an error: use
// GetFileMetadata to verify access.
func (s *GoogleDriveService) ListFiles(ctx context.Context, folderID string) ([]*drive.File, error) {
	query := fmt.Sprintf("'%s' in parents and trashed=false", folderID)

	var all []*drive.File
	pageToken := ""
	for {
		call := s.service.Files.List().
			Q(query).
			PageSize(1000).
			SupportsAllDrives(true).
			IncludeItemsFromAllDrives(true).
			Fields("nextPageToken, files(id, name, mimeType, size, createdTime, modifiedTime)")
		if pageToken != "" {
			call = call.PageToken(pageToken)
		}
		files, err := call.Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("failed to list files: %w", err)
		}
		all = append(all, files.Files...)
		if files.NextPageToken == "" {
			return all, nil
		}
		pageToken = files.NextPageToken
	}
}
