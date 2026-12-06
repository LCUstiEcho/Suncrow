package db

import (
	"context"
	"errors"
	"testing"
)

func TestChatBridgeUserLinks(t *testing.T) {
	_, d := openScratch(t, "chat_bridge_user_links")
	user, err := d.CreateUser(NewUser{Username: "bridge-user", Role: UserRoleOperator})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	link, err := d.SetChatBridgeUserLink(ctx, "telegram", "42", user.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if link.Kind != "telegram" || link.ChatUserID != "42" || link.UserID != user.ID ||
		link.Username != "bridge-user" || link.Role != UserRoleOperator || link.UserDisabled {
		t.Fatalf("link = %+v", link)
	}

	got, err := d.GetChatBridgeUserLink(ctx, "telegram", "42")
	if err != nil || got == nil || got.UserID != user.ID {
		t.Fatalf("GetChatBridgeUserLink = %+v, %v", got, err)
	}

	list, err := d.ListChatBridgeUserLinks(ctx, "telegram")
	if err != nil || len(list) != 1 || list[0].ChatUserID != "42" {
		t.Fatalf("ListChatBridgeUserLinks = %+v, %v", list, err)
	}

	if _, err := d.DisableUser(user.ID); err != nil {
		t.Fatal(err)
	}
	got, err = d.GetChatBridgeUserLink(ctx, "telegram", "42")
	if err != nil || got == nil || !got.UserDisabled {
		t.Fatalf("disabled user link = %+v, %v", got, err)
	}

	other, err := d.CreateUser(NewUser{Username: "bridge-other"})
	if err != nil {
		t.Fatal(err)
	}
	relinked, err := d.SetChatBridgeUserLink(ctx, "telegram", "42", other.ID, &user.ID)
	if err != nil || relinked.UserID != other.ID || relinked.LinkedBy == nil || *relinked.LinkedBy != user.ID {
		t.Fatalf("relinked = %+v, %v", relinked, err)
	}

	if ok, err := d.DeleteChatBridgeUserLink(ctx, "telegram", "42"); !ok || err != nil {
		t.Fatalf("DeleteChatBridgeUserLink = %v, %v", ok, err)
	}
	if got, err := d.GetChatBridgeUserLink(ctx, "telegram", "42"); got != nil || err != nil {
		t.Fatalf("link after delete = %+v, %v", got, err)
	}
	if ok, err := d.DeleteChatBridgeUserLink(ctx, "telegram", "42"); ok || err != nil {
		t.Fatalf("second DeleteChatBridgeUserLink = %v, %v", ok, err)
	}

	if _, err := d.SetChatBridgeUserLink(ctx, " ", "42", user.ID, nil); !errors.Is(err, ErrChatBridgeUserLinkInvalid) {
		t.Fatalf("blank kind err = %v, want ErrChatBridgeUserLinkInvalid", err)
	}
}
