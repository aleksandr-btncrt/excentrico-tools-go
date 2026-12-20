package services

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"

	"github.com/xuri/excelize/v2"
)

// xlsxMimeType is the mimeType Drive assigns to native Excel (.xlsx) files.
// The Sheets API cannot read values from files with this mimeType because
// they are not native Google Sheets documents (see issue #1).
const xlsxMimeType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

type GoogleSheetsService struct {
	service      *sheets.Service
	driveService *GoogleDriveService
}

// NewGoogleSheetsService creates a Google Sheets client. driveService is used
// as a fallback to detect and read files that are actually .xlsx documents
// stored in Drive rather than native Google Sheets. It may be nil, in which
// case ReadRange behaves exactly as before (Sheets API only).
func NewGoogleSheetsService(ctx context.Context, credentialsPath string, driveService *GoogleDriveService) (*GoogleSheetsService, error) {

	data, err := os.ReadFile(credentialsPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read credentials file: %v", err)
	}
	credentials, err := google.CredentialsFromJSON(ctx, data, sheets.SpreadsheetsScope)
	if err != nil {
		return nil, fmt.Errorf("failed to load credentials: %v", err)
	}

	service, err := sheets.NewService(ctx, option.WithCredentials(credentials))
	if err != nil {
		return nil, fmt.Errorf("failed to create sheets service: %v", err)
	}

	return &GoogleSheetsService{
		service:      service,
		driveService: driveService,
	}, nil
}

// ReadRange reads the values from spreadsheetID/rangeStr. If the file is a
// native Google Sheets document, it uses the Sheets API directly. If the
// file is actually an .xlsx document stored in Drive (which the Sheets API
// cannot read - see issue #1), it downloads the file via Drive and parses
// it locally instead.
func (s *GoogleSheetsService) ReadRange(ctx context.Context, spreadsheetID, rangeStr string) ([][]interface{}, error) {
	if s.driveService != nil {
		if file, err := s.driveService.GetFileMetadata(ctx, spreadsheetID); err == nil && file.MimeType == xlsxMimeType {
			return s.readRangeFromXLSX(ctx, spreadsheetID, rangeStr)
		}
	}

	resp, err := s.service.Spreadsheets.Values.Get(spreadsheetID, rangeStr).Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("failed to read range %s: %w", rangeStr, err)
	}

	return resp.Values, nil
}

// SheetTabs returns the tab names of the spreadsheet, in order. Like
// ReadRange it handles .xlsx files stored in Drive by parsing them locally.
func (s *GoogleSheetsService) SheetTabs(ctx context.Context, spreadsheetID string) ([]string, error) {
	if s.driveService != nil {
		if file, err := s.driveService.GetFileMetadata(ctx, spreadsheetID); err == nil && file.MimeType == xlsxMimeType {
			data, err := s.driveService.DownloadFileBytes(ctx, spreadsheetID)
			if err != nil {
				return nil, fmt.Errorf("failed to download xlsx file: %w", err)
			}
			return xlsxSheetNames(data)
		}
	}

	resp, err := s.service.Spreadsheets.Get(spreadsheetID).Fields("sheets.properties.title").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("failed to read spreadsheet tabs: %w", err)
	}
	tabs := make([]string, 0, len(resp.Sheets))
	for _, sh := range resp.Sheets {
		if sh.Properties != nil {
			tabs = append(tabs, sh.Properties.Title)
		}
	}
	return tabs, nil
}

// xlsxSheetNames lists the sheet names of raw xlsx bytes.
func xlsxSheetNames(data []byte) ([]string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer f.Close()
	return f.GetSheetList(), nil
}

// readRangeFromXLSX downloads the file identified by fileID from Drive and
// parses it locally as an xlsx document.
func (s *GoogleSheetsService) readRangeFromXLSX(ctx context.Context, fileID, rangeStr string) ([][]interface{}, error) {
	data, err := s.driveService.DownloadFileBytes(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("failed to download xlsx file: %v", err)
	}

	return parseXLSXRange(data, rangeStr)
}

// parseXLSXRange reads the sheet named in rangeStr (before the "!"
// separator) from raw xlsx bytes using excelize, returning the rows in the
// same shape ReadRange normally returns via the Sheets API.
func parseXLSXRange(data []byte, rangeStr string) ([][]interface{}, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsx file: %v", err)
	}
	defer f.Close()

	sheetName := rangeStr
	if idx := strings.Index(rangeStr, "!"); idx != -1 {
		sheetName = rangeStr[:idx]
	}
	// A1 notation quotes names with spaces ('CHECK LIST PROGRAMACION') and
	// doubles embedded quotes.
	if len(sheetName) >= 2 && strings.HasPrefix(sheetName, "'") && strings.HasSuffix(sheetName, "'") {
		sheetName = strings.ReplaceAll(sheetName[1:len(sheetName)-1], "''", "'")
	}

	rows, err := f.GetRows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("failed to read sheet %q from xlsx file: %v", sheetName, err)
	}

	values := make([][]interface{}, len(rows))
	for i, row := range rows {
		converted := make([]interface{}, len(row))
		for j, cell := range row {
			converted[j] = cell
		}
		values[i] = converted
	}

	return values, nil
}
