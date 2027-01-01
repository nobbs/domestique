/**
 * The rider's own Zwift account, on their own settings page.
 *
 * Zwift's own account credentials, not an OAuth token: there is no Zwift
 * application to register with, so the rider's email and password are stored
 * here, sealed, and never rendered back. A save carries only the boxes typed,
 * never a value already stored.
 */

import { IconDeviceGamepad2 } from "@tabler/icons-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { InfoDot } from "@/components/InsetForm";
import { Panel } from "@/components/PanelHeading";
import { useDeleteRiderZwiftCredentials, useSetRiderZwiftCredentials } from "../../api/generated";
import { riderProfileQuery } from "../../api/queries";
import { Skeleton } from "../../components/ui/skeleton";
import { SignInForm } from "./SignInForm";

function CardShell({ children }: { children: React.ReactNode }) {
  return (
    <Panel
      icon={<IconDeviceGamepad2 size={18} stroke={1.8} />}
      title="Zwift account"
      aside={
        <InfoDot label="Zwift account" framed>
          Zwift's API is unofficial and not supported by Zwift; your own account's terms of service
          still apply to reading it this way.
        </InfoDot>
      }
    >
      <div className="grid gap-3">{children}</div>
    </Panel>
  );
}

export function ZwiftAccountCard() {
  const queryClient = useQueryClient();
  const { data, isPending, isError } = useQuery(riderProfileQuery());
  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: riderProfileQuery().queryKey });
  const save = useSetRiderZwiftCredentials({
    mutation: { onSuccess: () => invalidate() },
  });
  const disconnect = useDeleteRiderZwiftCredentials({
    mutation: { onSuccess: () => invalidate() },
  });

  if (isPending) {
    return (
      <CardShell>
        <Skeleton className="h-40 w-full" role="status" aria-label="Loading your Zwift account" />
      </CardShell>
    );
  }
  if (isError) {
    return (
      <CardShell>
        <p className="text-sm text-[var(--alert)]" role="alert">
          The service did not say what your Zwift account holds.
        </p>
      </CardShell>
    );
  }

  return (
    <CardShell>
      <SignInForm
        name="Zwift account"
        connection="Zwift connection"
        stored={data.zwift}
        standing={
          data.zwift.signInRefused
            ? {
                tone: "alert",
                title: "Sign-in refused",
                note: "Zwift refused this email and password at the last check. Enter them again to resume.",
              }
            : {
                tone: "good",
                title: "Sign-in saved",
                detail: "It is used every six hours to check for new rides.",
              }
        }
        refused={data.zwift.signInRefused}
        save={save}
        disconnect={disconnect}
      />
    </CardShell>
  );
}
