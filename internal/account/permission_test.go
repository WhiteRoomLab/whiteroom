package account

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const permOtherAuthorID = "aut_01JB8Y6T2RG7M4XK9P2D5W8NQ4"

// permissionRow is a row of the table that 7.3 prints, written out again here so that the tests do not read the table of
// the code. Each cell says what a role may do: "all" is anything, "-" nothing, and the others only what the account
// owns: "owner" by Resource.Owner, "author" by Resource.Author (the profile that the account is linked to) and "self"
// by Resource.Account.
type permissionRow struct {
	permission Permission
	value      string // the value of the constant
	phrase     string // the end of "not allowed to ..." for a role that may not do it at all
	others     string // the end for a role that may do it only on its own, on what is not; empty if there is no such role
	admin      string
	editor     string
	author     string
	viewer     string
}

var permissionTable = []permissionRow{
	{ViewAdmin, "view", "view the admin screen", "", "all", "all", "all", "all"},
	{CreateEntry, "entry.create", "create entries", "", "all", "all", "all", "-"},
	{EditEntry, "entry.edit", "edit entries", "edit entries that other accounts made", "all", "all", "owner", "-"},
	{PublishEntry, "entry.publish", "publish entries", "publish entries that other accounts made", "all", "all", "owner", "-"},
	{DeleteEntry, "entry.delete", "delete entries", "delete entries that other accounts made", "all", "all", "owner", "-"},
	{EditHTML, "html.edit", "add or change html blocks", "", "all", "-", "-", "-"},
	{AddMedia, "media.add", "add media", "", "all", "all", "all", "-"},
	{EditMedia, "media.edit", "edit media", "edit media that other accounts uploaded", "all", "all", "owner", "-"},
	{DeleteMedia, "media.delete", "delete media", "delete media that other accounts uploaded", "all", "all", "owner", "-"},
	{CreateAuthor, "author.create", "create author profiles", "", "all", "all", "-", "-"},
	{EditAuthor, "author.edit", "edit author profiles", "edit author profiles other than its own", "all", "all", "author", "-"},
	{DeleteAuthor, "author.delete", "delete author profiles", "", "all", "all", "-", "-"},
	{EditTerms, "term.edit", "edit terms", "", "all", "all", "-", "-"},
	{EditMenus, "menu.edit", "edit menus", "", "all", "all", "-", "-"},
	{EditForms, "form.edit", "edit forms", "", "all", "all", "-", "-"},
	{EditRedirects, "redirect.edit", "edit redirects", "", "all", "all", "-", "-"},
	{EditSettings, "settings.edit", "edit the site settings", "", "all", "-", "-", "-"},
	{ManageBuilds, "builds.manage", "manage builds and releases", "", "all", "-", "-", "-"},
	{ManageAccounts, "accounts.manage", "manage accounts", "", "all", "-", "-", "-"},
	{EditSelf, "account.self", "edit its own account", "edit another account", "self", "self", "self", "self"},
	{ViewLogs, "logs.view", "view the logs", "", "all", "-", "-", "-"},
}

// cell returns the cell of the role; a role that the table does not have may do nothing.
func (r permissionRow) cell(role Role) string {
	switch role {
	case RoleAdmin:
		return r.admin
	case RoleEditor:
		return r.editor
	case RoleAuthor:
		return r.author
	case RoleViewer:
		return r.viewer
	}
	return "-"
}

// permTableOwns says what a cell that is not "all" or "-" means for the account and the resource.
func permTableOwns(cell string, a Account, resource Resource) bool {
	switch cell {
	case "owner":
		return resource.Owner != "" && resource.Owner == a.ID
	case "author":
		return a.Author != "" && resource.Author == a.Author
	case "self":
		return resource.Account != "" && resource.Account == a.ID
	}
	return false
}

// permRefusalText is the text of the refusal of an account: its ID, then its role (quoted if it is not one of Roles) or, if
// it is not active, its status.
func permRefusalText(a Account, phrase string) string {
	who := string(a.Role)
	if !slices.Contains(Roles(), a.Role) {
		who = strconv.Quote(who)
	}
	if a.Status != StatusActive {
		who = string(a.Status)
	}
	return a.ID + " (" + who + "): not allowed to " + phrase
}

// want returns whether the table allows the permission to the active account, and if not the text of the refusal.
func (r permissionRow) want(a Account, resource Resource) (allowed bool, text string) {
	cell := r.cell(a.Role)
	if cell == "all" || cell != "-" && permTableOwns(cell, a, resource) {
		return true, ""
	}
	if cell != "-" {
		return false, permRefusalText(a, r.others)
	}
	return false, permRefusalText(a, r.phrase)
}

// permissionAccount returns an active account that has something in every field, so that a check that reads a field it
// should not shows up. linked is the author profile that it is linked to, or "".
func permissionAccount(role Role, linked string) Account {
	return Account{
		ID: testUserID, Login: "login-marker", Name: "name-marker", Email: "email-marker@example.com", Role: role,
		Author: linked, Status: StatusActive, CreatedAt: testTime, CreatedBy: testCreatorID,
		CredentialsChangedAt: testTime.Add(time.Hour), Token: TokenInfo{Purpose: PurposeReset, ExpiresAt: testTime.Add(2 * time.Hour)},
	}
}

// permissionResources returns every resource made of an Owner, an Author and an Account that are the account's own,
// another one's or empty, so that the reading of a wrong field changes the answer.
func permissionResources() []Resource {
	owners := []string{testUserID, testCreatorID, ""}
	authors := []string{testAuthorID, permOtherAuthorID, ""}
	accounts := []string{testUserID, testCreatorID, ""}
	var resources []Resource
	for _, o := range owners {
		for _, au := range authors {
			for _, ac := range accounts {
				resources = append(resources, Resource{Owner: o, Author: au, Account: ac})
			}
		}
	}
	return resources
}

func permAllRoles() []Role {
	return append(Roles(), Role("root"), Role(""))
}

func TestCheckMatrix(t *testing.T) {
	resources := permissionResources()
	if len(resources) != 27 {
		t.Fatalf("permissionResources() has %d resources, want 27", len(resources))
	}
	for _, role := range Roles() {
		for _, linked := range []string{testAuthorID, ""} {
			a := permissionAccount(role, linked)
			p := Principal{Account: a}
			for _, row := range permissionTable {
				for _, resource := range resources {
					allowed, text := row.want(a, resource)
					name := string(role) + " linked to " + strconv.Quote(linked) + " " + string(row.permission) + " " + strconv.Quote(resource.Owner+" "+resource.Author+" "+resource.Account)
					err := Check(p, row.permission, resource)
					switch {
					case allowed && err != nil:
						t.Errorf("%s: Check() = %v, want nil", name, err)
					case !allowed && err == nil:
						t.Errorf("%s: Check() = nil, want %q", name, text)
					case !allowed && err.Error() != text:
						t.Errorf("%s: Check() = %q, want %q", name, err, text)
					case !allowed && !errors.Is(err, ErrForbidden):
						t.Errorf("%s: Check() = %v, which does not wrap ErrForbidden", name, err)
					}
					if got := Allowed(p, row.permission, resource); got != allowed {
						t.Errorf("%s: Allowed() = %v, want %v", name, got, allowed)
					}
				}
			}
		}
	}
}

func TestViaOwns(t *testing.T) {
	a := Account{ID: testUserID, Author: testAuthorID}
	unlinked := Account{ID: testUserID}
	nobody := Account{}
	mine := Resource{Owner: testUserID, Author: testAuthorID, Account: testUserID}
	others := Resource{Owner: testCreatorID, Author: permOtherAuthorID, Account: testCreatorID}
	tests := []struct {
		name     string
		v        via
		a        Account
		resource Resource
		want     bool
	}{
		{"nothing is owned", viaNothing, a, mine, false},
		{"a via that is not defined owns nothing", via(200), a, mine, false},
		{"owner", viaOwner, a, Resource{Owner: testUserID}, true},
		{"owner of another", viaOwner, a, others, false},
		{"owner is not read from the other fields", viaOwner, a, Resource{Author: testAuthorID, Account: testUserID}, false},
		{"empty owner", viaOwner, a, Resource{}, false},
		{"empty owner of an account without an ID", viaOwner, nobody, Resource{}, false},
		{"author", viaAuthor, a, Resource{Author: testAuthorID}, true},
		{"author of another", viaAuthor, a, others, false},
		{"author is not read from the other fields", viaAuthor, a, Resource{Owner: testUserID, Account: testUserID}, false},
		{"empty author of an unlinked account", viaAuthor, unlinked, Resource{}, false},
		{"a profile for an unlinked account", viaAuthor, unlinked, Resource{Author: testAuthorID}, false},
		{"account", viaAccount, a, Resource{Account: testUserID}, true},
		{"account of another", viaAccount, a, others, false},
		{"account is not read from the other fields", viaAccount, a, Resource{Owner: testUserID, Author: testAuthorID}, false},
		{"empty account", viaAccount, a, Resource{}, false},
		{"empty account of an account without an ID", viaAccount, nobody, Resource{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.v.owns(tt.a, tt.resource); got != tt.want {
				t.Errorf("owns() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestEditHTML checks html.edit, which the caller reads for Op.EditHTML of internal/edit: only an active administrator has it,
// on any resource.
func TestEditHTML(t *testing.T) {
	const phrase = "add or change html blocks"
	for _, role := range permAllRoles() {
		for _, resource := range permissionResources() {
			a := permissionAccount(role, testAuthorID)
			err := Check(Principal{Account: a}, EditHTML, resource)
			if role == RoleAdmin {
				if err != nil {
					t.Errorf("Check(admin, html.edit, %+v) = %v, want nil", resource, err)
				}
				continue
			}
			if want := permRefusalText(a, phrase); err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
				t.Errorf("Check(%q, html.edit, %+v) = %v, want %q", role, resource, err, want)
			}
		}
	}
	for _, status := range []Status{StatusPending, StatusDisabled} {
		a := permissionAccount(RoleAdmin, "")
		a.Status = status
		err := Check(Principal{Account: a}, EditHTML, Resource{})
		if want := permRefusalText(a, phrase); err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
			t.Errorf("Check(%s admin, html.edit) = %v, want %q", status, err, want)
		}
	}
}

func TestCheckInactive(t *testing.T) {
	statuses := []Status{StatusPending, StatusDisabled, "", "locked", "Active", "active "}
	resources := []Resource{
		{Owner: testUserID, Author: testAuthorID, Account: testUserID},
		{Owner: testCreatorID, Author: permOtherAuthorID, Account: testCreatorID},
		{},
	}
	for _, status := range statuses {
		for _, role := range permAllRoles() {
			a := permissionAccount(role, testAuthorID)
			a.Status = status
			for _, row := range permissionTable {
				for _, resource := range resources {
					err := Check(Principal{Account: a}, row.permission, resource)
					want := a.ID + " (" + string(status) + "): not allowed to " + row.phrase
					if err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
						t.Errorf("Check(%q account of the role %q, %s, %+v) = %v, want %q", status, role, row.permission, resource, err, want)
					}
					if Allowed(Principal{Account: a}, row.permission, resource) {
						t.Errorf("Allowed(%q account of the role %q, %s, %+v) = true", status, role, row.permission, resource)
					}
				}
			}
		}
	}
}

func TestCheckUnknownRole(t *testing.T) {
	resources := permissionResources()
	roles := []Role{
		"", "root", "Admin", "ADMIN", "admin ", " admin", "viewer2", "admin,editor", "*",
		"a\nb", "a\r\nb", "a\x00b", `a"b`, Role("a" + lineSeparator + "b"),
	}
	for _, role := range roles {
		a := permissionAccount(role, testAuthorID)
		for _, row := range permissionTable {
			for _, resource := range resources {
				err := Check(Principal{Account: a}, row.permission, resource)
				// A role that is not one of ours is quoted, so that it cannot put a line break or a quote into the text.
				want := a.ID + " (" + strconv.Quote(string(role)) + "): not allowed to " + row.phrase
				if err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
					t.Fatalf("Check(role %q, %s, %+v) = %v, want %q", role, row.permission, resource, err, want)
				}
				if strings.ContainsAny(err.Error(), "\n\r\x00"+lineSeparator) {
					t.Fatalf("Check(role %q, %s, %+v) = %q, which has a line break or a NUL", role, row.permission, resource, err)
				}
			}
		}
	}
}

func TestCheckUnknownPermission(t *testing.T) {
	permissions := []Permission{
		"", "entry", "entry.fly", "VIEW", "view ", " view", "entry.edit ", "Entry.Edit", "entries.edit", "accounts", "a\"b", "a\nb",
		"\x00", "view\x00", "logs.view,view", "*", "all",
	}
	own := Resource{Owner: testUserID, Author: testAuthorID, Account: testUserID}
	for _, role := range Roles() {
		a := permissionAccount(role, testAuthorID)
		for _, permission := range permissions {
			err := Check(Principal{Account: a}, permission, own)
			want := a.ID + " (" + string(role) + "): not allowed to do " + strconv.Quote(string(permission))
			if err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
				t.Errorf("Check(%s, %q) = %v, want %q", role, permission, err, want)
			} else if strings.ContainsAny(err.Error(), "\n\x00") {
				t.Errorf("Check(%s, %q) = %q, which has a line break or a NUL", role, permission, err)
			}
			if Allowed(Principal{Account: a}, permission, own) {
				t.Errorf("Allowed(%s, %q) = true", role, permission)
			}
		}
	}
	// An account that is not active gets its status in the text, for an unknown permission too.
	for _, status := range []Status{StatusPending, StatusDisabled} {
		a := permissionAccount(RoleAdmin, "")
		a.Status = status
		err := Check(Principal{Account: a}, "entry.fly", Resource{})
		if want := a.ID + " (" + string(status) + `): not allowed to do "entry.fly"`; err == nil || err.Error() != want {
			t.Errorf("Check(%s admin, an unknown permission) = %v, want %q", status, err, want)
		}
	}
}

func TestCheckZeroPrincipal(t *testing.T) {
	for _, row := range permissionTable {
		err := Check(Principal{}, row.permission, Resource{})
		want := " (): not allowed to " + row.phrase
		if err == nil || err.Error() != want || !errors.Is(err, ErrForbidden) {
			t.Errorf("Check(Principal{}, %s) = %v, want %q", row.permission, err, want)
		}
	}
	// An active account without an ID or a link owns nothing, not even what has an empty owner, profile or account.
	for _, role := range Roles() {
		a := Account{Role: role, Status: StatusActive}
		for _, permission := range []Permission{EditEntry, PublishEntry, DeleteEntry, EditMedia, DeleteMedia, EditAuthor, EditSelf} {
			if row := findRule(permission); row.grants.of(role) == reachOwn && Allowed(Principal{Account: a}, permission, Resource{}) {
				t.Errorf("Allowed(a %s without an ID or a link, %s, an empty resource) = true", role, permission)
			}
		}
	}
}

func TestPermissions(t *testing.T) {
	var want []Permission
	for _, row := range permissionTable {
		want = append(want, row.permission)
		if string(row.permission) != row.value {
			t.Errorf("the permission in the table is %q, want %q", row.permission, row.value)
		}
	}
	got := Permissions()
	if !slices.Equal(got, want) {
		t.Errorf("Permissions() = %v, want %v", got, want)
	}
	if len(got) != 21 {
		t.Errorf("Permissions() has %d permissions, want 21", len(got))
	}
	seen := map[Permission]bool{}
	for _, permission := range got {
		if seen[permission] {
			t.Errorf("%q is in Permissions() twice", permission)
		}
		seen[permission] = true
	}
	// Each call returns a slice of its own.
	got[0] = "changed"
	if again := Permissions(); !slices.Equal(again, want) {
		t.Errorf("Permissions() after a change of an earlier result = %v, want %v", again, want)
	}
	if got[0] != "changed" {
		t.Errorf("a later call of Permissions() changed the slice of an earlier call to %q", got[0])
	}
}

// TestPermissionConstants reads permission.go for its constants of type Permission: each is in Permissions() once and
// in the order of the file, so that a constant added without a row in the table of the code is found.
func TestPermissionConstants(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "permission.go", nil, 0)
	if err != nil {
		t.Fatalf("parsing permission.go: %v", err)
	}
	var names, values []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if typ, ok := vs.Type.(*ast.Ident); !ok || typ.Name != "Permission" {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					t.Fatalf("%s has no value", name.Name)
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("the value of %s is not a string literal", name.Name)
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("the value of %s: %v", name.Name, err)
				}
				names = append(names, name.Name)
				values = append(values, value)
			}
		}
	}
	var wantValues []string
	for _, permission := range Permissions() {
		wantValues = append(wantValues, string(permission))
	}
	if !slices.Equal(values, wantValues) {
		t.Errorf("the constants of type Permission in permission.go (%v) have the values %q, but Permissions() has %q", names, values, wantValues)
	}
	if len(names) != len(permissionTable) {
		t.Errorf("permission.go has %d constants of type Permission, want %d", len(names), len(permissionTable))
	}
}

// TestRulesWellFormed checks the table of the code against itself: a rule that reaches only what is the role's own says
// how to tell it and what to say if it is not, and a rule that does not has neither.
func TestRulesWellFormed(t *testing.T) {
	if len(rules) != len(permissionTable) {
		t.Fatalf("the code has %d rules, the test table %d", len(rules), len(permissionTable))
	}
	phrases := map[string]Permission{}
	for i, r := range rules {
		row := permissionTable[i]
		if r.permission != row.permission {
			t.Errorf("rule %d is %q, want %q", i, r.permission, row.permission)
		}
		if r.phrase == "" {
			t.Errorf("%s has no phrase", r.permission)
		}
		if prev, ok := phrases[r.phrase]; ok {
			t.Errorf("%s and %s have the same phrase %q", prev, r.permission, r.phrase)
		}
		phrases[r.phrase] = r.permission
		cells := []reach{r.grants.admin, r.grants.editor, r.grants.author, r.grants.viewer}
		hasOwn := false
		for _, c := range cells {
			switch c {
			case reachNo, reachAll:
			case reachOwn:
				hasOwn = true
			default:
				t.Errorf("%s has the reach %d, which is not defined", r.permission, c)
			}
		}
		if hasOwn && (r.own == viaNothing || r.others == "") {
			t.Errorf("%s reaches only what is the role's own, but it has own %d and others %q", r.permission, r.own, r.others)
		}
		if !hasOwn && (r.own != viaNothing || r.others != "") {
			t.Errorf("%s reaches nothing only on what is the role's own, but it has own %d and others %q", r.permission, r.own, r.others)
		}
		if r.others == r.phrase {
			t.Errorf("%s has the same phrase %q for a refusal of a role and for a refusal on a resource", r.permission, r.phrase)
		}
	}
}

// TestCheckReadsOnlyThePrincipalsRoleStatusAndLinks checks that the other fields of the account, and the session of the
// principal, change no answer.
func TestCheckReadsOnlyThePrincipalsRoleStatusAndLinks(t *testing.T) {
	resources := permissionResources()
	sessions := []Session{
		{},
		{AuthenticatedAt: testTime, ExpiresAt: testTime.Add(SessionLifetime), Factors: []Factor{FactorPassword}},
		{AuthenticatedAt: testTime.Add(-48 * time.Hour), ExpiresAt: testTime.Add(-36 * time.Hour), Factors: []Factor{"totp", "passkey", ""}},
		{ExpiresAt: testTime},
	}
	for _, status := range []Status{StatusActive, StatusPending, StatusDisabled} {
		for _, role := range permAllRoles() {
			for _, linked := range []string{testAuthorID, ""} {
				full := permissionAccount(role, linked)
				full.Status = status
				bare := Account{ID: full.ID, Role: full.Role, Status: full.Status, Author: full.Author}
				for _, session := range sessions {
					for _, row := range permissionTable {
						for _, resource := range resources {
							a, b := Check(Principal{Account: full, Session: session}, row.permission, resource), Check(Principal{Account: bare}, row.permission, resource)
							if (a == nil) != (b == nil) || a != nil && a.Error() != b.Error() {
								t.Fatalf("%s %s linked to %q, %s, %+v, session %+v: %v with every field, %v with only the ID, role, status and link",
									status, role, linked, row.permission, resource, session, a, b)
							}
							if Allowed(Principal{Account: full, Session: session}, row.permission, resource) != (b == nil) {
								t.Fatalf("%s %s, %s, %+v, session %+v: Allowed() is not whether Check() allows", status, role, row.permission, resource, session)
							}
						}
					}
				}
			}
		}
	}
}

func FuzzPermissionCheck(f *testing.F) {
	f.Add(testUserID, "editor", "active", testAuthorID, "entry.edit", testUserID, testAuthorID, testUserID)
	f.Add(testUserID, "author", "active", testAuthorID, "entry.edit", testCreatorID, "", "")
	f.Add(testUserID, "author", "active", "", "author.edit", "", "", "")
	f.Add(testUserID, "author", "active", testAuthorID, "author.edit", "", testAuthorID, "")
	f.Add(testUserID, "viewer", "active", "", "account.self", "", "", testUserID)
	f.Add(testUserID, "admin", "active", "", "accounts.manage", "", "", "")
	f.Add(testUserID, "admin", "disabled", "", "view", "", "", "")
	f.Add("", "admin", "active", "", "account.self", "", "", "")
	f.Add("", "", "", "", "", "", "", "")
	f.Add("a (b): not allowed to c", "Admin", "pending", "x", "view\n", "x", "x", "x")
	f.Fuzz(func(t *testing.T, id, role, status, linked, permission, owner, author, account string) {
		a := Account{ID: id, Role: Role(role), Status: Status(status), Author: linked}
		perm := Permission(permission)
		resource := Resource{Owner: owner, Author: author, Account: account}
		err := Check(Principal{Account: a}, perm, resource)
		if allowed := Allowed(Principal{Account: a}, perm, resource); allowed != (err == nil) {
			t.Fatalf("Allowed() = %v, but Check() = %v", allowed, err)
		}
		if err != nil {
			who := role
			if !slices.Contains(Roles(), Role(role)) {
				who = strconv.Quote(role)
			}
			if status != string(StatusActive) {
				who = status
			}
			if !errors.Is(err, ErrForbidden) || !strings.HasPrefix(err.Error(), id+" ("+who+"): not allowed to ") {
				t.Fatalf("Check() = %q, want an error that wraps ErrForbidden and starts with the ID and %q", err, who)
			}
			return
		}
		// Whatever was asked, an allowed check means an active account, a known role and a known permission, and the
		// viewer has only two permissions.
		if a.Status != StatusActive || !slices.Contains(Roles(), a.Role) || !slices.Contains(Permissions(), perm) {
			t.Fatalf("Check() allowed the permission %q to the %q account of the role %q", perm, a.Status, a.Role)
		}
		if a.Role == RoleViewer && perm != ViewAdmin && perm != EditSelf {
			t.Fatalf("Check() allowed the viewer %q", perm)
		}
		if perm == EditSelf && (a.ID == "" || account != a.ID) {
			t.Fatalf("Check() allowed EditSelf on the account %q to %q", account, a.ID)
		}
		if slices.Contains([]Permission{EditHTML, EditSettings, ManageBuilds, ManageAccounts, ViewLogs}, perm) && a.Role != RoleAdmin {
			t.Fatalf("Check() allowed %q to the role %q", perm, a.Role)
		}
	})
}
