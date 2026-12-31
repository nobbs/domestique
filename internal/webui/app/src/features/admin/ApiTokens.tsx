/**
 * The API tokens an administrator hands to a program: what is live, a way to
 * make one, and a way to end one. A token's value is shown once, by the answer
 * that created it; the service keeps only a digest.
 */

import { IconCheck, IconCopy, IconKey, IconPlus } from "@tabler/icons-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useId, useState } from "react";
import { useCreateApiToken, useRevokeApiToken } from "../../api/generated";
import { apiTokensQuery } from "../../api/queries";
import type { ApiToken, ApiTokenCreated } from "../../api/types";
import { Button } from "../../components/Button";
import { FormFooter, FormGroup, FormRow, InfoDot, RowInput } from "../../components/InsetForm";
import { Panel } from "../../components/PanelHeading";
import { Segmented } from "../../components/Segmented";
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "../../components/ui/alert-dialog";
import { Badge } from "../../components/ui/badge";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "../../components/ui/dialog";
import { Skeleton } from "../../components/ui/skeleton";
import { Spinner } from "../../components/ui/spinner";
import { Switch } from "../../components/ui/switch";
import { formatTimestamp } from "../../lib/format";

const LIFETIMES = [
  { key: "1", label: "1 day" },
  { key: "7", label: "7 days" },
  { key: "30", label: "30 days" },
  { key: "90", label: "90 days" },
  { key: "never", label: "Never" },
] as const;

const ABOUT =
  "A token lets a program use this service as you, without signing in. It cannot create or revoke tokens, sign in, act as another rider, delete all of a rider's routes from Wahoo at once, or change connected accounts and stored passwords.";

function CreateForm({ onCreated }: { onCreated: (created: ApiTokenCreated) => void }) {
  const id = useId();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [days, setDays] = useState<(typeof LIFETIMES)[number]["key"]>("30");
  const [writable, setWritable] = useState(false);
  const create = useCreateApiToken({
    mutation: {
      onSuccess: async (response) => {
        onCreated(response.data as ApiTokenCreated);
        await queryClient.invalidateQueries({ queryKey: apiTokensQuery().queryKey });
      },
    },
  });

  function submit(event: FormEvent) {
    event.preventDefault();
    create.mutate({
      data: { name: name.trim(), writable, expiresInDays: days === "never" ? null : Number(days) },
    });
  }

  return (
    <form className="flex flex-col gap-4" onSubmit={submit}>
      <FormGroup>
        <FormRow label="Name" htmlFor={`${id}-name`}>
          <RowInput
            id={`${id}-name`}
            className="sm:w-64"
            value={name}
            maxLength={60}
            autoComplete="off"
            placeholder="What will use it"
            onChange={(event) => setName(event.target.value)}
          />
        </FormRow>
        <FormRow label="Expires after">
          <Segmented
            label="Expires after"
            size="sm"
            items={LIFETIMES}
            value={days}
            onChange={setDays}
          />
        </FormRow>
        <FormRow
          label="Allow changes"
          hint="Off, the token can only read. On, it can also start syncs and other tasks, edit and delete plans, and change settings that hold no passwords."
        >
          <Switch checked={writable} aria-label="Allow changes" onCheckedChange={setWritable} />
        </FormRow>
      </FormGroup>
      <FormFooter>
        {create.isError ? (
          <p className="text-sm text-[var(--alert)]" role="alert">
            The token was not created.
          </p>
        ) : null}
        <Button type="submit" variant="default" disabled={!name.trim() || create.isPending}>
          {create.isPending ? <Spinner aria-label="Creating" /> : null}
          Create token
        </Button>
      </FormFooter>
    </form>
  );
}

function CreatedValue({ created, onDone }: { created: ApiTokenCreated; onDone: () => void }) {
  const [copied, setCopied] = useState(false);

  return (
    <div className="flex flex-col gap-3 rounded-xl bg-[color-mix(in_oklab,var(--good)_10%,transparent)] p-3.5 text-sm">
      <p>
        <strong className="font-semibold">{created.token.name}</strong> is ready. Copy it now: it
        will not be shown again.
      </p>
      <RowInput
        readOnly
        aria-label="Token value"
        className="font-mono sm:w-full"
        value={created.value}
        onFocus={(event) => event.target.select()}
      />
      <FormFooter>
        <Button
          icon={copied ? <IconCheck stroke={1.8} /> : <IconCopy stroke={1.8} />}
          onClick={() =>
            navigator.clipboard.writeText(created.value).then(
              () => setCopied(true),
              () => setCopied(false),
            )
          }
        >
          {copied ? "Copied" : "Copy"}
        </Button>
        <Button onClick={onDone}>Done</Button>
      </FormFooter>
    </div>
  );
}

function RevokeButton({ token }: { token: ApiToken }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const revoke = useRevokeApiToken({
    mutation: {
      onSuccess: async () => {
        await queryClient.invalidateQueries({ queryKey: apiTokensQuery().queryKey });
        setOpen(false);
      },
    },
  });

  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <AlertDialogTrigger
        render={<Button variant="destructive" />}
        aria-label={`Revoke ${token.name}`}
      >
        Revoke
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Revoke {token.name}?</AlertDialogTitle>
          <AlertDialogDescription>
            Whatever uses this token is refused from its next request. This cannot be undone.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {revoke.isError ? (
          <p className="text-sm text-[var(--alert)]" role="alert">
            The token was not revoked. It still works.
          </p>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel render={<Button variant="outline" />}>Cancel</AlertDialogCancel>
          <Button
            variant="destructive"
            disabled={revoke.isPending}
            onClick={() => revoke.mutate({ tokenId: token.id })}
          >
            {revoke.isPending ? <Spinner aria-label="Revoking" /> : null}
            Revoke token
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

const access = (token: ApiToken) => (
  <Badge variant={token.writable ? "default" : "secondary"}>
    {token.writable ? "Can make changes" : "Read-only"}
  </Badge>
);

/** On a phone every column but the button folds under the name. */
function TokenTable({ tokens }: { tokens: readonly ApiToken[] }) {
  // Named only where there is somebody else to tell apart.
  const owners = new Set(tokens.map((token) => token.owner)).size > 1;

  return (
    <table className="w-full text-left text-sm">
      <thead className="max-sm:sr-only">
        <tr className="border-[var(--rule)] border-b text-[var(--ink-2)]">
          <th className="py-2 pr-3 font-medium">Name</th>
          <th className="py-2 pr-3 font-medium">Access</th>
          <th className="py-2 pr-3 font-medium">Expires</th>
          <th className="py-2 pr-3 font-medium">Last used</th>
          <th className="py-2 font-medium">
            <span className="sr-only">Revoke</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {tokens.map((token) => (
          <tr
            key={token.id}
            className="border-[var(--rule)] border-b last:border-0 max-sm:relative max-sm:flex max-sm:flex-col max-sm:items-start max-sm:gap-1 max-sm:py-3 max-sm:pr-24 sm:[&>td]:py-2 sm:[&>td]:pr-3"
          >
            <td className="font-semibold">
              {token.name}{" "}
              <span className="font-normal text-[var(--ink-2)] text-xs">
                #{token.id}
                {owners ? ` · ${token.owner}` : null}
              </span>
            </td>
            <td>{access(token)}</td>
            <td className="text-[var(--ink-2)] max-sm:text-xs">
              <span className="sm:hidden">Expires </span>
              {token.expiresAt ? formatTimestamp(token.expiresAt) : "never"}
            </td>
            <td className="text-[var(--ink-2)] max-sm:text-xs">
              <span className="sm:hidden">Last used </span>
              {formatTimestamp(token.lastUsedAt)}
            </td>
            <td className="text-right max-sm:absolute max-sm:top-3 max-sm:right-0 sm:pr-0!">
              <RevokeButton token={token} />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function Tokens() {
  const { data, isPending, isError } = useQuery(apiTokensQuery());
  if (isPending) {
    return <Skeleton className="h-24 w-full" role="status" aria-label="Loading tokens" />;
  }
  if (isError) {
    return (
      <p className="text-sm text-[var(--alert)]">The service did not say which tokens exist.</p>
    );
  }
  if (data.tokens.length === 0) {
    return <p className="text-[var(--ink-2)] text-sm">No token exists.</p>;
  }

  return <TokenTable tokens={data.tokens} />;
}

export function ApiTokens() {
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<ApiTokenCreated | null>(null);

  return (
    <Panel
      icon={<IconKey size={18} stroke={1.8} />}
      title="API tokens"
      aside={
        <div className="flex items-center gap-2">
          <InfoDot label="API tokens" framed>
            {ABOUT}
          </InfoDot>
          <Dialog
            open={open}
            onOpenChange={(next) => {
              setOpen(next);
              setCreated(null);
            }}
          >
            <DialogTrigger render={<Button variant="default" icon={<IconPlus stroke={1.8} />} />}>
              New token
            </DialogTrigger>
            <DialogContent className="sm:max-w-lg">
              <DialogHeader>
                <DialogTitle>New API token</DialogTitle>
                <DialogDescription>{ABOUT}</DialogDescription>
              </DialogHeader>
              {created ? (
                <CreatedValue created={created} onDone={() => setOpen(false)} />
              ) : (
                <CreateForm onCreated={setCreated} />
              )}
            </DialogContent>
          </Dialog>
        </div>
      }
    >
      <Tokens />
    </Panel>
  );
}
