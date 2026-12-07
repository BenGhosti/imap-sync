package zohox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Account is one Zoho mailbox reachable with the current token.
type Account struct {
	ID    string
	Email string
}

// Folder is one Zoho mail folder. Name is the full path (e.g. "Archive/2024")
// built from the parent chain so nested folders cannot collide.
type Folder struct {
	ID       string
	Name     string
	Type     string
	ParentID string
}

// Message is one entry of a folder listing.
type Message struct {
	ID           string
	FolderID     string
	Subject      string
	From         string
	To           string
	ReceivedTime int64 // unix seconds
	Size         int64
	Seen         bool
	Flagged      bool
}

type accountsResponse struct {
	Data []struct {
		AccountID      string `json:"accountId"`
		PrimaryEmail   string `json:"primaryEmailAddress"`
		MailboxAddress string `json:"mailboxAddress"`
	} `json:"data"`
}

type folderEntry struct {
	FolderID       string `json:"folderId"`
	FolderName     string `json:"folderName"`
	FolderType     string `json:"folderType"`
	ParentFolderID string `json:"parentFolderId"`
}

type foldersResponse struct {
	Data []folderEntry `json:"data"`
}

type messagesResponse struct {
	Data []struct {
		MessageID string     `json:"messageId"`
		FolderID  string     `json:"folderId"`
		Subject   jsonString `json:"subject"`
		From      jsonString `json:"fromAddress"`
		To        jsonString `json:"toAddress"`
		Received  jsonInt    `json:"receivedTime"`
		Size      jsonInt    `json:"size"`
		Status    jsonString `json:"status"`
		FlagID    jsonString `json:"flagid"`
		SentDate  jsonInt    `json:"sentDateInGMT"`
	} `json:"data"`
}

// jsonInt accepts numbers and numeric strings. Zoho is inconsistent: some
// endpoints return timestamps as JSON strings, others as numbers.
type jsonInt int64

func (n *jsonInt) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		*n = 0
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*n = jsonInt(v)
		return nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		*n = jsonInt(int64(f))
		return nil
	}
	// Unknown format: treat as missing instead of failing the whole page.
	*n = 0
	return nil
}

// jsonString accepts JSON strings and bare scalars (numbers, booleans), the
// same way jsonInt does.
type jsonString string

func (s *jsonString) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*s = ""
		return nil
	}
	if raw[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = jsonString(v)
		return nil
	}
	*s = jsonString(raw)
	return nil
}

type originalMessageResponse struct {
	Data struct {
		Content string `json:"content"`
	} `json:"data"`
}

// Accounts lists the mailboxes the token can access.
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	var resp accountsResponse
	if err := c.GetJSON(ctx, "/accounts", &resp); err != nil {
		return nil, err
	}
	out := make([]Account, 0, len(resp.Data))
	for _, a := range resp.Data {
		email := a.PrimaryEmail
		if email == "" {
			email = a.MailboxAddress
		}
		out = append(out, Account{ID: a.AccountID, Email: email})
	}
	return out, nil
}

// ResolveAccountID returns the stored account id or the first accessible one.
func (c *Client) ResolveAccountID(ctx context.Context, stored string) (string, error) {
	if strings.TrimSpace(stored) != "" {
		return stored, nil
	}
	accounts, err := c.Accounts(ctx)
	if err != nil {
		return "", err
	}
	if len(accounts) == 0 {
		return "", fmt.Errorf("Zoho returned no mail accounts for this token")
	}
	return accounts[0].ID, nil
}

// Folders lists the folders of one mailbox with full path names.
func (c *Client) Folders(ctx context.Context, accountID string) ([]Folder, error) {
	path := "/accounts/" + url.PathEscape(accountID) + "/folders"
	var resp foldersResponse
	if err := c.GetJSON(ctx, path, &resp); err != nil {
		return nil, err
	}

	byID := make(map[string]folderEntry, len(resp.Data))
	for _, f := range resp.Data {
		byID[f.FolderID] = f
	}

	seen := make(map[string]bool, len(resp.Data))
	out := make([]Folder, 0, len(resp.Data))
	for _, f := range resp.Data {
		name := folderPath(f, byID)
		if seen[name] {
			name = name + " (" + f.FolderID + ")"
		}
		seen[name] = true
		parent := f.ParentFolderID
		if parent == "0" {
			parent = ""
		}
		out = append(out, Folder{
			ID:       f.FolderID,
			Name:     name,
			Type:     f.FolderType,
			ParentID: parent,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func folderPath(f folderEntry, byID map[string]folderEntry) string {
	parts := []string{displayName(f)}
	current := f
	for i := 0; i < 32; i++ {
		parentID := current.ParentFolderID
		parent, ok := byID[parentID]
		if parentID == "" || parentID == "0" || !ok {
			break
		}
		parts = append(parts, displayName(parent))
		current = parent
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "/")
}

func displayName(f folderEntry) string {
	name := strings.TrimSpace(f.FolderName)
	if name == "" {
		name = f.FolderType
	}
	if name == "" {
		name = f.FolderID
	}
	return strings.ReplaceAll(name, "/", "-")
}

// Messages returns one page of a folder listing (1-based start).
func (c *Client) Messages(ctx context.Context, accountID, folderID string, start, limit int) ([]Message, error) {
	query := url.Values{}
	query.Set("folderId", folderID)
	query.Set("start", strconv.Itoa(start))
	query.Set("limit", strconv.Itoa(limit))
	query.Set("sortBy", "date")
	query.Set("sortorder", "false")

	path := "/accounts/" + url.PathEscape(accountID) + "/messages/view?" + query.Encode()
	var resp messagesResponse
	if err := c.GetJSON(ctx, path, &resp); err != nil {
		return nil, err
	}

	out := make([]Message, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.MessageID == "" {
			continue
		}
		received := int64(m.Received)
		if received == 0 {
			received = int64(m.SentDate)
		}
		if received > 1e12 { // milliseconds
			received /= 1000
		}
		out = append(out, Message{
			ID:           m.MessageID,
			FolderID:     m.FolderID,
			Subject:      string(m.Subject),
			From:         string(m.From),
			To:           string(m.To),
			ReceivedTime: received,
			Size:         int64(m.Size),
			Seen:         string(m.Status) == "1",
			Flagged:      strings.EqualFold(string(m.FlagID), "important"),
		})
	}
	return out, nil
}

// OriginalMessage downloads the raw RFC 822 message (.eml bytes).
func (c *Client) OriginalMessage(ctx context.Context, accountID, messageID string) ([]byte, error) {
	path := "/accounts/" + url.PathEscape(accountID) + "/messages/" + url.PathEscape(messageID) + "/originalmessage"
	var resp originalMessageResponse
	if err := c.GetJSON(ctx, path, &resp); err != nil {
		return nil, err
	}
	raw := []byte(resp.Data.Content)
	if len(raw) == 0 {
		return nil, fmt.Errorf("zoho returned an empty message body for %s", messageID)
	}
	return raw, nil
}
