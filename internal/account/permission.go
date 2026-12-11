package account

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// Permission is what a role may or may not do (7.3). Its value is its name in the table of 7.3.
type Permission string

const (
	// ViewAdmin covers the admin screen and reading the documents on it.
	ViewAdmin Permission = "view"
	// CreateEntry covers CreateEntry and CreateTranslation of internal/edit.
	CreateEntry Permission = "entry.create"
	// EditEntry covers SaveRevision.
	EditEntry Permission = "entry.edit"
	// PublishEntry covers Publish, Unpublish, Archive and Schedule; PublishScheduled has none, as Schedule is checked.
	PublishEntry Permission = "entry.publish"
	// DeleteEntry covers Delete of an entry.
	DeleteEntry Permission = "entry.delete"
	// EditHTML covers adding or changing html blocks in SaveRevision and CreateTranslation (6.5.4); the caller sets
	// Op.EditHTML of internal/edit by it.
	EditHTML Permission = "html.edit"
	// AddMedia covers AddMedia.
	AddMedia Permission = "media.add"
	// EditMedia covers Save of a medium and ReplaceMedia.
	EditMedia Permission = "media.edit"
	// DeleteMedia covers Delete of a medium.
	DeleteMedia Permission = "media.delete"
	// CreateAuthor covers Create of an author profile.
	CreateAuthor Permission = "author.create"
	// EditAuthor covers Save of an author profile.
	EditAuthor Permission = "author.edit"
	// DeleteAuthor covers Delete of an author profile.
	DeleteAuthor Permission = "author.delete"
	// EditTerms covers Create, Save and Delete of a term.
	EditTerms Permission = "term.edit"
	// EditMenus covers Create, Save and Delete of a menu.
	EditMenus Permission = "menu.edit"
	// EditForms covers Create, Save and Delete of a form.
	EditForms Permission = "form.edit"
	// EditRedirects covers Create, Save and Delete of a redirect.
	EditRedirects Permission = "redirect.edit"
	// EditSettings covers SaveSettings.
	EditSettings Permission = "settings.edit"
	// ManageBuilds covers Rebuild, Rollback and Resume of internal/publish.
	ManageBuilds Permission = "builds.manage"
	// ManageAccounts covers the account operations on other accounts.
	ManageAccounts Permission = "accounts.manage"
	// EditSelf covers the name, the email address and the credentials of one's own account.
	EditSelf Permission = "account.self"
	// ViewLogs covers the login history and the activity log (7.4).
	ViewLogs Permission = "logs.view"
)

// Resource is what a permission is used on; Check reads the field that the permission is about.
type Resource struct {
	// Owner is the createdBy of an entry or the uploadedBy of a medium. An empty Owner is nobody's.
	Owner string
	// Author is the ID of the author profile that the operation changes.
	Author string
	// Account is the ID of the account that the operation changes.
	Account string
}

// Principal is who asks to use a permission: the account, as it is, and the session that it asks with. Check reads the
// account's ID, role, status and link to an author profile, and nothing of the session yet. The Session tells how the
// account's session was authenticated, which later rules may require for some permissions (7.3 on stronger
// authentication); callers pass the principal on as it is. A Principal that no session made, as in a test or a command,
// has the zero Session.
type Principal struct {
	Account Account
	Session Session
}

var ErrForbidden = errors.New("not allowed")

type reach uint8

const (
	reachNo  reach = iota // not at all
	reachOwn              // only on what is its own, as the rule says
	reachAll              // on anything
)

type grants struct{ admin, editor, author, viewer reach }

// of is reachNo for a role that is not one of Roles.
func (g grants) of(role Role) reach {
	switch role {
	case RoleAdmin:
		return g.admin
	case RoleEditor:
		return g.editor
	case RoleAuthor:
		return g.author
	case RoleViewer:
		return g.viewer
	}
	return reachNo
}

// via says which field of a Resource makes it the account's own.
type via uint8

const (
	viaNothing via = iota
	viaOwner       // Resource.Owner is the ID of the account
	viaAuthor      // Resource.Author is the author profile that the account is linked to
	viaAccount     // Resource.Account is the ID of the account
)

// owns reports whether resource is the account's own. An empty ID or link is nobody's.
func (v via) owns(a Account, resource Resource) bool {
	switch v {
	case viaOwner:
		return a.ID != "" && resource.Owner == a.ID
	case viaAuthor:
		return a.Author != "" && resource.Author == a.Author
	case viaAccount:
		return a.ID != "" && resource.Account == a.ID
	case viaNothing:
	}
	return false
}

// rule is the row of a permission in the table of 7.3. A stronger authentication that a permission needs (7.3) is one
// more field here, which Check reads next to the grants.
type rule struct {
	permission Permission
	// phrase ends the text "not allowed to ..." of a refusal.
	phrase string
	grants grants
	// own tells what is the account's own, for a role that reaches only that; others is the phrase for what is not.
	own    via
	others string
}

// rules lists the permissions in the order of the table of 7.3 and of Permissions.
var rules = []rule{
	{permission: ViewAdmin, phrase: "view the admin screen", grants: grants{reachAll, reachAll, reachAll, reachAll}},
	{permission: CreateEntry, phrase: "create entries", grants: grants{reachAll, reachAll, reachAll, reachNo}},
	{
		permission: EditEntry, phrase: "edit entries", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaOwner, others: "edit entries that other accounts made",
	},
	{
		permission: PublishEntry, phrase: "publish entries", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaOwner, others: "publish entries that other accounts made",
	},
	{
		permission: DeleteEntry, phrase: "delete entries", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaOwner, others: "delete entries that other accounts made",
	},
	{permission: EditHTML, phrase: "add or change html blocks", grants: grants{reachAll, reachNo, reachNo, reachNo}},
	{permission: AddMedia, phrase: "add media", grants: grants{reachAll, reachAll, reachAll, reachNo}},
	{
		permission: EditMedia, phrase: "edit media", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaOwner, others: "edit media that other accounts uploaded",
	},
	{
		permission: DeleteMedia, phrase: "delete media", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaOwner, others: "delete media that other accounts uploaded",
	},
	{permission: CreateAuthor, phrase: "create author profiles", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{
		permission: EditAuthor, phrase: "edit author profiles", grants: grants{reachAll, reachAll, reachOwn, reachNo},
		own: viaAuthor, others: "edit author profiles other than its own",
	},
	{permission: DeleteAuthor, phrase: "delete author profiles", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{permission: EditTerms, phrase: "edit terms", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{permission: EditMenus, phrase: "edit menus", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{permission: EditForms, phrase: "edit forms", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{permission: EditRedirects, phrase: "edit redirects", grants: grants{reachAll, reachAll, reachNo, reachNo}},
	{permission: EditSettings, phrase: "edit the site settings", grants: grants{reachAll, reachNo, reachNo, reachNo}},
	{permission: ManageBuilds, phrase: "manage builds and releases", grants: grants{reachAll, reachNo, reachNo, reachNo}},
	{permission: ManageAccounts, phrase: "manage accounts", grants: grants{reachAll, reachNo, reachNo, reachNo}},
	{
		permission: EditSelf, phrase: "edit its own account", grants: grants{reachOwn, reachOwn, reachOwn, reachOwn},
		own: viaAccount, others: "edit another account",
	},
	{permission: ViewLogs, phrase: "view the logs", grants: grants{reachAll, reachNo, reachNo, reachNo}},
}

// Permissions returns the permissions in the order of the table of 7.3.
func Permissions() []Permission {
	permissions := make([]Permission, len(rules))
	for i, r := range rules {
		permissions[i] = r.permission
	}
	return permissions
}

func findRule(permission Permission) *rule {
	for i := range rules {
		if rules[i].permission == permission {
			return &rules[i]
		}
	}
	return nil
}

// Check returns nil if the principal may use the permission on the resource, and else an error that wraps ErrForbidden.
// It allows nothing that it does not know: an account that is not active, a role that is not one of Roles, and a
// permission that is not one of Permissions.
func Check(p Principal, permission Permission, resource Resource) error {
	a := p.Account
	r := findRule(permission)
	switch {
	case r == nil:
		return refuse(a, fmt.Sprintf("do %q", permission))
	case a.Status != StatusActive:
		return refuse(a, r.phrase)
	}
	g := r.grants.of(a.Role)
	switch {
	case g == reachAll || (g == reachOwn && r.own.owns(a, resource)):
		return nil
	case g == reachOwn:
		return refuse(a, r.others)
	}
	return refuse(a, r.phrase)
}

func Allowed(p Principal, permission Permission, resource Resource) bool {
	return Check(p, permission, resource) == nil
}

// refuse's text has the ID of the account, its role or, if it is not active, its status, and the phrase: nothing else of
// the account or the resource. A role that is not one of Roles, which a row of another build can have, is quoted.
func refuse(a Account, phrase string) error {
	who := string(a.Role)
	if !slices.Contains(Roles(), a.Role) {
		who = strconv.Quote(who)
	}
	if a.Status != StatusActive {
		who = string(a.Status)
	}
	return fmt.Errorf("%s (%s): %w to %s", a.ID, who, ErrForbidden, phrase)
}
