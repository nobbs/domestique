import type { Meta, StoryObj } from "@storybook/react-vite";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useState } from "react";
import { riderProfileQuery } from "../../api/queries";
import type { RiderProfile } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { MyWhooshAccountCard } from "./MyWhooshAccountCard";

function Seeded({ mywhoosh }: { mywhoosh: RiderProfile["mywhoosh"] }): ReactNode {
  const [client] = useState(() => {
    const next = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(next, riderProfileQuery().queryKey, {
      profile: {},
      suggestions: {},
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh,
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    } satisfies RiderProfile);

    return next;
  });

  return (
    <QueryClientProvider client={client}>
      <div className="max-w-2xl p-4">
        <MyWhooshAccountCard />
      </div>
    </QueryClientProvider>
  );
}

const meta = {
  title: "Settings/MyWhooshAccountCard",
  component: MyWhooshAccountCard,
} satisfies Meta<typeof MyWhooshAccountCard>;

export default meta;

type Story = StoryObj<typeof meta>;

const checked = (lastCheck: NonNullable<RiderProfile["mywhoosh"]["lastCheck"]>): Story => ({
  render: () => (
    <Seeded
      mywhoosh={{
        emailSet: true,
        passwordSet: true,
        lastCheck,
        checkedAt: "2027-01-01T14:20:00Z",
      }}
    />
  ),
});

export const NotConnected: Story = {
  render: () => <Seeded mywhoosh={{ emailSet: false, passwordSet: false }} />,
};

export const Connected = checked("connected");
export const WaitingForApproval = checked("approval");
export const SignedInElsewhere = checked("busy");
export const Refused = checked("refused");
export const Unreachable = checked("unreachable");
export const Changed = checked("changed");
