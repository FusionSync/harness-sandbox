import React, { useState } from 'react';
import { Code2, KeyRound, Terminal } from 'lucide-react';
import { Button } from '../components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card';
import { ConsoleInput, ConsoleTabs, CopyButton } from '../components/primitives';
import type { ControlAPI, PairingStartResponse } from '../api';

interface PairingPageProps {
  api: ControlAPI;
  onNotify: (msg: string, tone?: 'info' | 'error') => void;
}

const L1_SNIPPET = `// L1 Zero-Callback JWT (10 lines, Node.js) — sign with your JWKS/OIDC key
import jwt from 'jsonwebtoken';
const token = jwt.sign({
  tenant_id: 'acme',
  user_id: 'bob',
  roles: ['user'],
  groups: ['team-eng'],
  peer_grants: [{ externalId: 'asset-gpu-01', preset: 'collaborator', protocols: ['dsh.v2'] }],
}, PRIVATE_KEY, { algorithm: 'RS256', keyid: 'k1', expiresIn: '15m' });
// Pass "Authorization: Bearer " + token directly to harness-control — zero callbacks!`;

const L2_SNIPPET = `# L2 Event Push (idempotent by externalRef + monotonic revision)
curl -X PUT "$CONTROL_URL/v1/grants/by-ref/crm-share-42" \\
  -H "Authorization: Bearer $SERVICE_TOKEN" -H "Content-Type: application/json" \\
  -d '{"subject":{"tenantId":"acme","type":"group","id":"team-eng"},"selector":{"labels":{"env":"prod"}},"preset":"viewer","revision":1}'

# Sub-2s Kill Switch (overrides unexpired JWTs & severs live WS/proxy immediately)
curl -X POST "$CONTROL_URL/v1/principals/bob/revoke" \\
  -H "Authorization: Bearer $SERVICE_TOKEN" -H "Content-Type: application/json" \\
  -d '{"tenantId":"acme","reason":"offboarding"}'`;

const L3_SNIPPET = `// L3 Optional Enterprise Policy Webhook (<=1.5s timeout, HMAC-SHA256, SSRF protected)
// Set HARNESS_CONTROL_POLICY_WEBHOOK_URL and HARNESS_CONTROL_POLICY_WEBHOOK_SECRET_FILE
import crypto from 'node:crypto';
export function verifyPolicyWebhook(secret, req, rawBody) {
  const ts = req.headers['x-harness-policy-timestamp'];
  const sig = req.headers['x-harness-policy-signature'];
  const expected = crypto.createHmac('sha256', secret).update(ts + '.' + rawBody).digest('hex');
  return crypto.timingSafeEqual(Buffer.from(expected), Buffer.from(String(sig || '')));
}
// Return HTTP 200: { "allowed": true, "preset": "collaborator", "matchedRule": "ticket-123" }`;

function SnippetBox({ code }: { code: string }) {
  return (
    <div className="relative">
      <div className="absolute right-2.5 top-2.5">
        <CopyButton text={code} label="Copy" />
      </div>
      <pre className="overflow-x-auto rounded-md border border-border bg-background p-4 pr-20 font-mono text-xs leading-relaxed text-foreground">
        {code}
      </pre>
    </div>
  );
}

export const PairingPage: React.FC<PairingPageProps> = ({ api, onNotify }) => {
  const [ttl, setTtl] = useState('300');
  const [loading, setLoading] = useState(false);
  const [pairing, setPairing] = useState<PairingStartResponse | null>(null);
  const [tab, setTab] = useState('l1');

  const handleGenerate = async () => {
    setLoading(true);
    try {
      const sec = Math.max(30, Number(ttl) || 300);
      const res = await api.startPairing(sec);
      setPairing(res);
      onNotify('Generated one-time pairing code', 'info');
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setLoading(false);
    }
  };

  const pairCmd = pairing
    ? `dsh mesh --pair ${pairing.code} --control ${window.location.origin}`
    : '';

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <KeyRound className="h-4 w-4 text-primary" />
            One-Time Edge Device Pairing (`--pair`)
          </CardTitle>
          <CardDescription>
            Generate a single-use enrollment code for desktop or BYO servers (builtin auth provider).
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-muted-foreground">TTL (seconds)</span>
            <div className="w-28">
              <ConsoleInput
                type="number"
                min={30}
                max={3600}
                value={ttl}
                onChange={(e) => setTtl(e.target.value)}
              />
            </div>
            <Button onClick={() => void handleGenerate()} disabled={loading}>
              {loading ? 'Generating…' : 'Generate Pairing Code'}
            </Button>
          </div>

          {pairing && (
            <div className="rounded-lg border border-cyan-500/40 bg-cyan-500/10 p-4 space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="text-xs text-muted-foreground">Pairing Code:</span>
                  <span className="font-mono text-base font-bold tracking-wider text-cyan-600 dark:text-cyan-300">
                    {pairing.code}
                  </span>
                  <CopyButton text={pairing.code} label="Copy Code" />
                </div>
                <span className="font-mono text-[11px] text-muted-foreground">
                  expires {pairing.expiresAt}
                </span>
              </div>
              <div className="flex items-center justify-between gap-2 rounded-md border border-border bg-background px-3 py-2 font-mono text-xs">
                <div className="flex items-center gap-2 overflow-x-auto">
                  <Terminal className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span>{pairCmd}</span>
                </div>
                <CopyButton text={pairCmd} label="Copy CLI" />
              </div>
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Code2 className="h-4 w-4 text-primary" />
            Progressive Permission Quickstart (L1 / L2 / L3)
          </CardTitle>
          <CardDescription>
            Copy-ready snippets for zero-callback JWTs, idempotent push bindings, sub-2s kill switch, and enterprise policy webhooks.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <ConsoleTabs
            value={tab}
            onValueChange={setTab}
            items={[
              { value: 'l1', label: 'L1 Zero-Callback JWT (10 lines)', content: <SnippetBox code={L1_SNIPPET} /> },
              { value: 'l2', label: 'L2 Event Push & Kill Switch', content: <SnippetBox code={L2_SNIPPET} /> },
              { value: 'l3', label: 'L3 Policy Webhook', content: <SnippetBox code={L3_SNIPPET} /> },
            ]}
          />
        </CardContent>
      </Card>
    </div>
  );
};
