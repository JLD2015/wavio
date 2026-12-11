# Email: formal reports to the owner

Reports (a dry run's report, the monthly audit report, anything the owner asks to have
emailed) go to `jdalton@daltoncollective.com`, sent by **Mira** (`mira@daltoncollective.com`,
"Mira | Dalton Collective") through **Microsoft Graph**. This is the same setup the accounting
tasks use (`JLD2015/accounting-assistant`, `docs/mailbox.md` and `docs/microsoft-graph.md`,
read 2026-11-09); the parts a Wavio task needs are copied here. Email nobody else.

## Credentials

The Graph app "Mira automations": environment variables `MS_GRAPH_TENANT_ID`,
`MS_GRAPH_CLIENT_ID` and `MS_GRAPH_CLIENT_SECRET` on the Claude environment the task runs in
("Wavio"). Never print the secret. If the variables are missing, don't send: send a Wavio
request (`ops/docs/asks.md`) asking the owner to add them to the "Wavio" environment
(the same values as on the "Accounting" environment), and say where the report was saved.

**Token:** `POST https://login.microsoftonline.com/$MS_GRAPH_TENANT_ID/oauth2/v2.0/token` with
form fields `client_id`, `client_secret`, `grant_type=client_credentials` and
`scope=https://graph.microsoft.com/.default`. Send `Authorization: Bearer <access_token>`;
a token lasts about an hour.

## Sending

`POST https://graph.microsoft.com/v1.0/users/mira@daltoncollective.com/sendMail` with

```json
{"message": {"subject": "...", "body": {"contentType": "HTML", "content": "..."},
  "toRecipients": [{"emailAddress": {"address": "jdalton@daltoncollective.com"}}],
  "attachments": [{"@odata.type": "#microsoft.graph.fileAttachment",
    "name": "erpnext-audit-2026-12.md", "contentType": "text/markdown",
    "contentBytes": "<base64>"}]},
 "saveToSentItems": true}
```

A `202` means accepted. Then confirm it is in Sent Items (`GET
.../users/mira@daltoncollective.com/mailFolders/SentItems/messages?$top=5&$select=subject,sentDateTime`)
before saying it was sent. If Graph refuses, get a fresh token and try once more; if it still
refuses, send a Wavio alert and send nothing. Never send through the Microsoft 365
connector (it strips the signature) or through ERPNext.

## Writing the body

**Two looks, by who receives it** (owner, 2026-11-29: "Can we improve the look of the emails we received from MIRA? These are only for the ones we received (anything with a daltoncollective.com address) outgoing emails to any other address should still look human (like someone typed it in outlook)", then "Use the same styling as our website"):

- **Only Dalton Collective addresses** (every To and Cc ends `@daltoncollective.com`: the
  owner's reports, dry-run reports, review reports and memos): **the report layout,
  `ops/docs/report-email.html`**, styled like www.daltoncollective.com. Use its header (area
  `Wavio`, the title, the one-line run and period, the Live or Dry run pill), an *In short*
  box first, a *Needs you* box when something waits on the owner, then one numbered section
  per item the task file's report lists, in its order. Tables, status lines and before and
  after text use its blocks. The task file still decides what the email says; the layout only
  decides how it looks. Where a task file names plain tags for such an email (`<p>`, `<h3>`,
  `<table>`), use the layout's blocks for them.
- **Anyone else, or a mix of the two** (suppliers, agents, tenants, brokers, SARS, an
  accountant): **plain**, as a person types it in Outlook, as below. Never the report layout,
  its colours, its boxes or its pill.

Both end with Mira's signature, with no sign-off before it.

### Plain emails

These emails all go to the owner, so they use the report layout above. If a task ever writes
to anyone else: HTML (`contentType` `HTML`), plain paragraphs, lists as `<ul>`/`<li>`, tables as
plain `<table>` with a 1px border. Escape `&` and `<`. Wrap the text in

```html
<div style="font-family:Arial,Helvetica,sans-serif;font-size:14px;line-height:21px;color:#292b29;">
<p style="margin:0 0 12px 0;">…</p>
</div>
```

then put **Mira's signature** (`ops/docs/mira-signature.html`, without its header comment) straight
after the last paragraph, exactly as it is. No sign-off ("Regards", "Mira", etc.): the
signature does that (owner, 2026-11-06).
