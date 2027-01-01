/**
 * The body of a card for an account this service signs in to with the rider's
 * own email and password. A stored pair shows how it stands, with the form put
 * away until the rider changes it. Neither value is ever rendered back, and a
 * save carries only the boxes typed.
 */

import { type FormEvent, type ReactNode, useId, useState } from "react";
import { FormFooter, FormGroup, FormRow, SecretInput } from "@/components/InsetForm";
import { InsetList, InsetRow, RowNote, type RowTone } from "@/components/InsetList";
import { Spinner } from "@/components/ui/spinner";
import { Button } from "../../components/Button";

export interface Standing {
  tone: RowTone;
  title: string;
  detail?: string | undefined;
  /** What the rider has to do, or can expect. */
  note?: string;
}

interface Edited {
  email?: string;
  password?: string;
}

interface Mutation<Variables> {
  isPending: boolean;
  isError: boolean;
  mutate: (variables: Variables, options?: { onSuccess?: () => void }) => void;
}

export function SignInForm({
  name,
  connection,
  stored,
  standing,
  refused,
  save,
  disconnect,
  action,
}: {
  /** What the rider knows the pair as, such as "Zwift account". */
  name: string;
  /** What the status row is announced as, such as "Zwift connection". */
  connection: string;
  stored: { emailSet: boolean; passwordSet: boolean };
  standing: Standing;
  /** The stored pair was refused, which only typing it again resolves. */
  refused: boolean;
  save: Mutation<{ data: Edited }>;
  disconnect: Mutation<void>;
  /** A further button beside a stored pair. */
  action?: ReactNode;
}) {
  const id = useId();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [editing, setEditing] = useState(false);
  const close = () => {
    setEmail("");
    setPassword("");
    setEditing(false);
  };

  const entered = stored.emailSet && stored.passwordSet;
  const showForm = !entered || editing || refused;

  const disconnectButton = (
    <Button
      variant="outline"
      aria-label={`Disconnect ${name}`}
      disabled={disconnect.isPending || (!stored.emailSet && !stored.passwordSet)}
      onClick={() => disconnect.mutate(undefined, { onSuccess: close })}
    >
      {disconnect.isPending ? <Spinner aria-label="Disconnecting" /> : null}
      Disconnect
    </Button>
  );

  return (
    <>
      {entered ? (
        <div role="status" aria-label={connection}>
          <InsetList>
            <InsetRow
              tone={standing.tone}
              title={standing.title}
              detail={standing.detail}
              note={
                standing.note ? <RowNote tone={standing.tone}>{standing.note}</RowNote> : undefined
              }
            />
          </InsetList>
        </div>
      ) : null}
      {showForm ? (
        <form
          className="grid gap-5"
          onSubmit={(event: FormEvent) => {
            event.preventDefault();
            save.mutate(
              { data: { ...(email !== "" && { email }), ...(password !== "" && { password }) } },
              { onSuccess: close },
            );
          }}
        >
          <FormGroup>
            <FormRow label="Email" htmlFor={`${id}-email`}>
              <SecretInput
                id={`${id}-email`}
                isSet={stored.emailSet}
                value={email}
                onChange={(event) => setEmail(event.target.value)}
              />
            </FormRow>
            <FormRow label="Password" htmlFor={`${id}-password`}>
              <SecretInput
                id={`${id}-password`}
                isSet={stored.passwordSet}
                value={password}
                onChange={(event) => setPassword(event.target.value)}
              />
            </FormRow>
          </FormGroup>
          <FormFooter>
            {editing ? (
              <Button variant="outline" onClick={close}>
                Cancel
              </Button>
            ) : (
              disconnectButton
            )}
            <Button
              type="submit"
              variant="default"
              aria-label={`Save ${name}`}
              disabled={save.isPending || (email === "" && password === "")}
            >
              {save.isPending ? <Spinner aria-label="Saving" /> : null}
              Save
            </Button>
          </FormFooter>
        </form>
      ) : (
        <FormFooter>
          {action}
          <Button
            variant="outline"
            aria-label={`Change sign-in: ${name}`}
            onClick={() => setEditing(true)}
          >
            Change sign-in
          </Button>
          {disconnectButton}
        </FormFooter>
      )}
      {save.isError ? (
        <p className="text-sm text-[var(--alert)]" role="alert">
          Your {name} was not saved.
        </p>
      ) : null}
      {disconnect.isError ? (
        <p className="text-sm text-[var(--alert)]" role="alert">
          Your {name} was not disconnected.
        </p>
      ) : null}
    </>
  );
}
