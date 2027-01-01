/**
 * The rider's own MyWhoosh account, on their own settings page.
 *
 * MyWhoosh offers no application to register with, so the service signs in with
 * the rider's email and password. Unlike Zwift it may ask the rider to approve
 * that sign-in, or refuse it while another device is signed in, so the card says
 * what the last check came to.
 */

import { IconDeviceGamepad } from "@tabler/icons-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, type ReactNode, useEffect, useId, useState } from "react";
import { FormFooter, FormGroup, FormRow, InfoDot, SecretInput } from "@/components/InsetForm";
import { InsetList, InsetRow, RowNote, type RowTone } from "@/components/InsetList";
import { Panel } from "@/components/PanelHeading";
import { Spinner } from "@/components/ui/spinner";
import {
  useDeleteRiderMyWhooshCredentials,
  useSetRiderMyWhooshCredentials,
} from "../../api/generated";
import { riderProfileQuery } from "../../api/queries";
import type { RiderProfile } from "../../api/types";
import { Button } from "../../components/Button";
import { Skeleton } from "../../components/ui/skeleton";
import { formatTimestamp } from "../../lib/format";

type Account = RiderProfile["mywhoosh"];

/** How often and for how long the card asks what a check it started came to. */
const CHECK_POLL_MS = 2_000;
const CHECK_WATCH_MS = 90_000;

interface Standing {
  tone: RowTone;
  title: string;
  /** What the rider has to do, or can expect, when the account is not being read. */
  note?: string;
}

const LAST_CHECK: Record<NonNullable<Account["lastCheck"]>, Standing> = {
  connected: { tone: "good", title: "Connected" },
  refused: {
    tone: "alert",
    title: "Sign-in refused",
    note: "MyWhoosh refused this email and password. Enter them again to resume.",
  },
  approval: {
    tone: "hold",
    title: "Waiting for your approval",
    note: "MyWhoosh has sent you an email about a new device. Approve it there, then choose Check again.",
  },
  busy: {
    tone: "hold",
    title: "Signed in on another device",
    note: "MyWhoosh allows one device at a time, and this service never signs yours out. Close the MyWhoosh app; the next check is within six hours.",
  },
  unreachable: {
    tone: "hold",
    title: "MyWhoosh did not answer",
    note: "The next check is made automatically.",
  },
  changed: {
    tone: "alert",
    title: "MyWhoosh has changed something",
    note: "It answered in a way this service does not understand, so new rides are not read until the service is updated. Rides already stored are safe.",
  },
};

function standing(account: Account, checking: boolean): Standing {
  if (account.lastCheck) {
    return LAST_CHECK[account.lastCheck];
  }

  return checking
    ? { tone: "quiet", title: "Checking your account" }
    : { tone: "hold", title: "Not checked yet", note: "The first check is made automatically." };
}

function CardShell({ children }: { children: ReactNode }) {
  return (
    <Panel
      icon={<IconDeviceGamepad size={18} stroke={1.8} />}
      title="MyWhoosh account"
      aside={
        <InfoDot label="MyWhoosh account" framed>
          MyWhoosh offers no official way to read your rides, and its terms forbid automated access
          and sharing your password, so it could suspend your account. Your password is stored
          encrypted and used only to read your rides.
        </InfoDot>
      }
    >
      <div className="grid gap-3">{children}</div>
    </Panel>
  );
}

export function MyWhooshAccountCard() {
  const id = useId();
  const queryClient = useQueryClient();
  const [watching, setWatching] = useState(false);
  const { data, isPending, isError } = useQuery({
    ...riderProfileQuery(),
    refetchInterval: watching ? CHECK_POLL_MS : false,
  });
  const answered = data?.mywhoosh.lastCheck !== undefined;
  useEffect(() => {
    if (!watching) {
      return;
    }
    if (answered) {
      setWatching(false);

      return;
    }
    const timeout = setTimeout(() => setWatching(false), CHECK_WATCH_MS);

    return () => clearTimeout(timeout);
  }, [watching, answered]);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [editing, setEditing] = useState(false);
  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: riderProfileQuery().queryKey });
  const save = useSetRiderMyWhooshCredentials({
    mutation: {
      onSuccess: async () => {
        setEmail("");
        setPassword("");
        setEditing(false);
        // First the save's own answer, which has dropped the previous check's.
        await invalidate();
        setWatching(true);
      },
    },
  });
  const disconnect = useDeleteRiderMyWhooshCredentials({
    mutation: {
      onSuccess: () => {
        setWatching(false);
        setEditing(false);

        return invalidate();
      },
    },
  });

  if (isPending) {
    return (
      <CardShell>
        <Skeleton
          className="h-40 w-full"
          role="status"
          aria-label="Loading your MyWhoosh account"
        />
      </CardShell>
    );
  }
  if (isError) {
    return (
      <CardShell>
        <p className="text-sm text-[var(--alert)]" role="alert">
          The service did not say what your MyWhoosh account holds.
        </p>
      </CardShell>
    );
  }

  const account = data.mywhoosh;
  const entered = account.emailSet && account.passwordSet;
  const checking = entered && !answered && (watching || save.isPending);
  const now = standing(account, checking);
  // A refused pair is only ever resolved by typing it again, so the form is already open.
  const showForm = !entered || editing || account.lastCheck === "refused";

  const onSave = () => {
    save.mutate({
      data: { ...(email !== "" && { email }), ...(password !== "" && { password }) },
    });
  };

  const checkAgain = (
    <Button
      variant="outline"
      aria-label="Check MyWhoosh again"
      disabled={save.isPending || checking}
      onClick={() => save.mutate({ data: {} })}
    >
      {checking ? <Spinner aria-label="Checking" /> : null}
      Check again
    </Button>
  );
  const disconnectButton = (
    <Button
      variant="outline"
      aria-label="Disconnect MyWhoosh account"
      disabled={disconnect.isPending || (!account.emailSet && !account.passwordSet)}
      onClick={() => disconnect.mutate()}
    >
      {disconnect.isPending ? <Spinner aria-label="Disconnecting" /> : null}
      Disconnect
    </Button>
  );

  return (
    <CardShell>
      {entered ? (
        <div role="status" aria-label="MyWhoosh connection">
          <InsetList>
            <InsetRow
              tone={now.tone}
              title={now.title}
              detail={
                account.checkedAt ? `Checked ${formatTimestamp(account.checkedAt)}` : undefined
              }
              note={now.note ? <RowNote tone={now.tone}>{now.note}</RowNote> : undefined}
            />
          </InsetList>
        </div>
      ) : null}
      {showForm ? null : (
        <FormFooter>
          {checkAgain}
          <Button variant="outline" onClick={() => setEditing(true)}>
            Change sign-in
          </Button>
          {disconnectButton}
        </FormFooter>
      )}
      {showForm ? (
        <form
          className="grid gap-5"
          onSubmit={(event: FormEvent) => {
            event.preventDefault();
            onSave();
          }}
        >
          <FormGroup>
            <FormRow label="Email" htmlFor={`${id}-email`}>
              <SecretInput
                id={`${id}-email`}
                isSet={account.emailSet}
                value={email}
                onChange={(event) => setEmail(event.target.value)}
              />
            </FormRow>
            <FormRow label="Password" htmlFor={`${id}-password`}>
              <SecretInput
                id={`${id}-password`}
                isSet={account.passwordSet}
                value={password}
                onChange={(event) => setPassword(event.target.value)}
              />
            </FormRow>
          </FormGroup>
          <FormFooter>
            {editing ? (
              <Button variant="outline" onClick={() => setEditing(false)}>
                Cancel
              </Button>
            ) : (
              disconnectButton
            )}
            <Button
              variant="default"
              aria-label="Save MyWhoosh account"
              disabled={save.isPending || (email === "" && password === "")}
              onClick={onSave}
            >
              {save.isPending ? <Spinner aria-label="Saving" /> : null}
              Save
            </Button>
          </FormFooter>
        </form>
      ) : null}
      {save.isError ? (
        <p className="text-sm text-[var(--alert)]" role="alert">
          Your MyWhoosh account was not saved.
        </p>
      ) : null}
      {disconnect.isError ? (
        <p className="text-sm text-[var(--alert)]" role="alert">
          Your MyWhoosh account was not disconnected.
        </p>
      ) : null}
    </CardShell>
  );
}
