package poster

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// ┌─ UMUMIY "OnDex" MIJOZI (ONDEXECOSY-691) ─────────────────────────────┐
// incomingOrders.createIncomingOrder client_id yoki phone'ni talab qiladi
// (hujjat: "phone - обязательный параметр если не указан client_id").
// Egasi qarori: mijoz telefoni Poster'ga yuborilmaydi. Shuning uchun har
// Poster akkauntida BITTA umumiy mijoz ("OnDex") yaratiladi - 0% li
// chegirma guruhida (bonus ham, chegirma ham yo'q) - va hamma OnDex
// buyurtmasi shu client_id bilan yuboriladi.
// └──────────────────────────────────────────────────────────────────────┘

// ClientGroup — clients.getGroups elementi.
type ClientGroup struct {
	ID       flexString `json:"client_groups_id"`
	Name     string     `json:"client_groups_name"`
	Discount flexString `json:"client_groups_discount"`
	Loyalty  flexString `json:"loyalty_type"`
	Deleted  flexString `json:"delete"`
}

// ClientGroups — clients.getGroups.
func (c *Client) ClientGroups(ctx context.Context) ([]ClientGroup, error) {
	var out []ClientGroup
	if err := c.get(ctx, "clients.getGroups", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateClientGroup — 0% li chegirma guruhi (loyalty_type 2).
func (c *Client) CreateClientGroup(ctx context.Context, name string) (string, error) {
	f := url.Values{}
	f.Set("client_groups_name", name)
	f.Set("loyalty_type", "2")
	f.Set("client_groups_discount", "0")
	var id flexString
	if err := c.postForm(ctx, "clients.createGroup", f, &id); err != nil {
		return "", err
	}
	if id == "" || id == "0" {
		return "", fmt.Errorf("%w: clients.createGroup: ID yo'q", ErrUpstream)
	}
	return string(id), nil
}

// CreateClient — telefonsiz mijoz (faqat nom va guruh).
func (c *Client) CreateClient(ctx context.Context, name, groupID, comment string) (string, error) {
	f := url.Values{}
	f.Set("client_name", name)
	f.Set("client_groups_id_client", groupID)
	f.Set("discount_per", "0")
	if comment != "" {
		f.Set("comment", comment)
	}
	var id flexString
	if err := c.postForm(ctx, "clients.createClient", f, &id); err != nil {
		return "", err
	}
	if n, err := strconv.Atoi(string(id)); err != nil || n <= 0 {
		return "", fmt.Errorf("%w: clients.createClient: ID yo'q", ErrUpstream)
	}
	return string(id), nil
}

// GroupClient — clients.getClients elementi (faqat ID).
type GroupClient struct {
	ID      flexString `json:"client_id"`
	Deleted flexString `json:"delete"`
}

// ClientsInGroup — guruhdagi mijozlar (ko'pi bilan 5 ta).
func (c *Client) ClientsInGroup(ctx context.Context, groupID string) ([]GroupClient, error) {
	q := url.Values{}
	q.Set("group_id", groupID)
	q.Set("num", "5")
	q.Set("offset", "0")
	var out []GroupClient
	if err := c.get(ctx, "clients.getClients", q, &out); err != nil {
		return nil, err
	}
	return out, nil
}
