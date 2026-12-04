// Package client is the Core's HTTP adapter for the membership microservice.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FullStackKlerant/musicjam/backend/membership"
)

type APIError struct {
	Status  int
	Message string
}

func (err *APIError) Error() string {
	return fmt.Sprintf("membership service: status %d: %s", err.Status, err.Message)
}

type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 2 * time.Second}}
}

func (client *Client) call(method, roomCode, action string, body any, actor string, result any) error {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	endpoint := client.baseURL + "/rooms/" + url.PathEscape(roomCode) + action
	request, err := http.NewRequest(method, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if actor != "" {
		request.Header.Set("X-Actor-ID", actor)
	}
	response, err := client.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return &APIError{Status: response.StatusCode, Message: strings.TrimSpace(string(message))}
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	if err := decoder.Decode(result); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("invalid membership response")
	}
	return nil
}

// Bootstrap migrates a legacy room only when it does not already exist. Existing
// service-owned state wins after restarts, including previously removed guests.
func (client *Client) Bootstrap(code string, snapshot membership.Snapshot) (membership.Snapshot, error) {
	var state membership.Snapshot
	err := client.call(http.MethodPut, code, "", snapshot, "", &state)
	return state, err
}

func (client *Client) Add(code, userID, name string) (membership.Snapshot, error) {
	var state membership.Snapshot
	err := client.call(http.MethodPost, code, "/members", map[string]string{"userId": userID, "name": name}, "", &state)
	return state, err
}

func (client *Client) List(code string) ([]membership.Member, error) {
	var members []membership.Member
	err := client.call(http.MethodGet, code, "/members", nil, "", &members)
	return members, err
}

func (client *Client) Authorize(code, userID string) (membership.Member, error) {
	var member membership.Member
	err := client.call(http.MethodPost, code, "/authorize", map[string]string{"userId": userID}, "", &member)
	member.UserID = userID
	return member, err
}

func (client *Client) Remove(code, actor, memberID string) (membership.Removal, error) {
	var removed membership.Removal
	err := client.call(http.MethodDelete, code, "/members/"+url.PathEscape(memberID), nil, actor, &removed)
	return removed, err
}
