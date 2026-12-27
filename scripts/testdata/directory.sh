# Sourced by test-postgres.sh in the disposable two-company workspace.
export ADMIN_ALPHA_OIDC_FILE="$work/test-oidc.json"
cat >"$ADMIN_ALPHA_OIDC_FILE" <<'JSON'
{
  "issuer":"https://id.example",
  "client_id":"desk",
  "client_secret":"fixture",
  "authorization_endpoint":"https://id.example/auth",
  "token_endpoint":"https://id.example/token",
  "redirect_uri":"https://alpha.localhost:18444/auth/oidc/callback",
  "jwks_uri":"https://id.example/keys",
  "directory":true
}
JSON
sync_alpha() {
  printf '{"tenant":"%s","issuer":"https://id.example","client_id":"desk","changes":[%s]}' "${2-alpha}" "$1" |
    ./workspace -tenant alpha -sync-directory
}
new='{"subject":"a1","username":"staff1","role":"viewer","active":true,"version":1,"initial_password":"fixture staff password"}'
promote='{"subject":"a1","username":"staff1","role":"editor","active":true,"version":2}'
disable='{"subject":"a1","username":"staff1","role":"editor","active":false,"version":3}'
if sync_alpha "$new" beta; then exit 1; fi
sync_alpha "$new"
sync_alpha "$new"
[[ $(sql -d alpha -c "SELECT policy->>'fullRole' FROM shanraq_admin.staff WHERE username='staff1'") == false ]]
[[ $(sql -d beta -c "SELECT count(*) FROM shanraq_admin.accounts WHERE username='staff1'") == 0 ]]
if sync_alpha "$promote,${new/a1/a2}"; then exit 1; fi
[[ $(sql -d alpha -c "SELECT version FROM shanraq_admin.directory WHERE subject='a1'") == 1 ]]
if sync_alpha "${new/staff1/seller}"; then exit 1; fi
if sync_alpha "${promote/editor/owner}"; then exit 1; fi
if sync_alpha "${promote/editor/viewer}" beta; then exit 1; fi
sync_alpha "$promote"
[[ $(sql -d alpha -c "SELECT roles->>0 FROM shanraq_admin.accounts WHERE username='staff1'") == *.editor ]]
sql -d alpha -c "INSERT INTO shanraq_admin.sessions(digest,username,revision,expires_at,idle_until)
 SELECT decode(repeat('ab',32),'hex'),username,revision,now()+interval '1 hour',now()+interval '1 hour'
 FROM shanraq_admin.accounts WHERE username='staff1'"
sync_alpha "$disable"
if sync_alpha "$promote"; then exit 1; fi
if sync_alpha "${disable/false/true}"; then exit 1; fi
[[ $(sql -d alpha -c "SELECT disabled FROM shanraq_admin.accounts WHERE username='staff1'") == t ]]
[[ $(sql -d alpha -c "SELECT count(*) FROM shanraq_admin.sessions WHERE username='staff1'") == 0 ]]
[[ $(sql -d alpha -c "SELECT count(*) FROM shanraq_admin.audit WHERE actor='@directory'") == 3 ]]
echo "Directory provisioning, isolation, rollback and revocation passed."
