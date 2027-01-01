/**
 * The rider's own Wahoo email and password, used only to sign in the way an
 * ELEMNT does and give each synced route the identity the device keys it by.
 */

import { IconDeviceWatch } from "@tabler/icons-react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { InfoDot } from "@/components/InsetForm";
import { Panel } from "@/components/PanelHeading";
import { useDeleteRiderWahooCredentials, useSetRiderWahooCredentials } from "../../api/generated";
import { riderProfileQuery } from "../../api/queries";
import { Skeleton } from "../../components/ui/skeleton";
import { SignInForm } from "./SignInForm";

function CardShell({ children }: { children: React.ReactNode }) {
  return (
    <Panel
      icon={<IconDeviceWatch size={18} stroke={1.8} />}
      title="Wahoo device sign-in"
      aside={
        <InfoDot label="Wahoo device routes" framed>
          Wahoo's public API cannot give a route the identity an ELEMNT keys it by, so without this
          every route lands in one slot on the device and they overwrite each other. With your Wahoo
          email and password the service signs in the way your ELEMNT does, only to label your
          routes. The device API is unofficial.
        </InfoDot>
      }
    >
      <div className="grid gap-3">{children}</div>
    </Panel>
  );
}

export function WahooDeviceCard() {
  const queryClient = useQueryClient();
  const { data, isPending, isError } = useQuery(riderProfileQuery());
  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: riderProfileQuery().queryKey });
  const save = useSetRiderWahooCredentials({
    mutation: { onSuccess: () => invalidate() },
  });
  const disconnect = useDeleteRiderWahooCredentials({
    mutation: { onSuccess: () => invalidate() },
  });

  if (isPending) {
    return (
      <CardShell>
        <Skeleton
          className="h-40 w-full"
          role="status"
          aria-label="Loading your Wahoo device sign-in"
        />
      </CardShell>
    );
  }
  if (isError) {
    return (
      <CardShell>
        <p className="text-sm text-[var(--alert)]" role="alert">
          The service did not say what your Wahoo device sign-in holds.
        </p>
      </CardShell>
    );
  }

  return (
    <CardShell>
      <SignInForm
        name="Wahoo device sign-in"
        connection="Wahoo device connection"
        stored={data.wahoo}
        standing={
          data.wahoo.signInRefused
            ? {
                tone: "alert",
                title: "Sign-in refused",
                note: "Wahoo refused this email and password at the last sync. Enter them again to resume.",
              }
            : {
                tone: "good",
                title: "Sign-in saved",
                detail: "It is used at each sync to label your routes.",
              }
        }
        refused={data.wahoo.signInRefused}
        save={save}
        disconnect={disconnect}
      />
    </CardShell>
  );
}
