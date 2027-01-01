/**
 * The body of a card for an account this service signs in to with the rider's
 * own email and password. A stored pair shows how it stands, with the form put
 * away until the rider changes it. Neither value is ever rendered back, and a
 * save carries only the boxes typed.
 */

import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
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
  /** Forgets how the last attempt ended. */
  reset: () => void;
}

/**
 * Keeps the keyboard in the card when the control just used is taken away: on
 * the first box where the form is out, and otherwise on the button that opens
 * it. A rider who has since gone elsewhere on the page is left there.
 */
function useKeptFocus(shape: string) {
  const card = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const used = useRef(false);
  const shown = useRef(shape);
  useEffect(() => {
    if (shown.current === shape) {
      return;
    }
    shown.current = shape;
    // A control that was removed leaves the focus on the body.
    const active = document.activeElement;
    if (used.current && (active === document.body || card.current?.contains(active))) {
      (field.current ?? opener.current)?.focus();
    }
  }, [shape]);
  const use = () => {
    used.current = true;
  };

  // Safari does not focus a button that is clicked, so a click counts as well.
  return { field, opener, card: { ref: card, onFocus: use, onClick: use } };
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
  const [closed, setClosed] = useState(0);
  const close = () => {
    setEmail("");
    setPassword("");
    setEditing(false);
    setClosed((times) => times + 1);
  };
  const forget = () => {
    save.reset();
    disconnect.reset();
  };

  const entered = stored.emailSet && stored.passwordSet;
  const showForm = !entered || editing || refused;
  const { field, opener, card } = useKeptFocus(`${showForm} ${entered} ${closed}`);

  const disconnectButton = (
    <Button
      variant="outline"
      aria-label={`Disconnect ${name}`}
      disabled={disconnect.isPending || (!stored.emailSet && !stored.passwordSet)}
      onClick={() => {
        save.reset();
        disconnect.mutate(undefined, { onSuccess: close });
      }}
    >
      {disconnect.isPending ? <Spinner aria-label="Disconnecting" /> : null}
      Disconnect
    </Button>
  );

  return (
    <div className="contents" {...card}>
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
          aria-label={name}
          onSubmit={(event: FormEvent) => {
            event.preventDefault();
            disconnect.reset();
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
                ref={field}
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
              // Off while a save runs: closing the form would not stop it.
              <Button
                variant="outline"
                disabled={save.isPending}
                onClick={() => {
                  forget();
                  close();
                }}
              >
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
            ref={opener}
            variant="outline"
            aria-label={`Change sign-in: ${name}`}
            onClick={() => {
              forget();
              setEditing(true);
            }}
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
    </div>
  );
}
