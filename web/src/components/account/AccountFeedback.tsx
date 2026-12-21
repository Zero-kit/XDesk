export type AccountMessage = { kind: "success" | "error"; text: () => string };

export function AccountFeedback({ message }: { message: AccountMessage | null }) {
  if (!message) return null;
  const error = message.kind === "error";
  return (
    <p
      role={error ? "alert" : "status"}
      className={`min-w-0 break-words text-xs ${
        error ? "text-error-text dark:text-hud-danger" : "text-emerald-text dark:text-online"
      }`}
    >
      {message.text()}
    </p>
  );
}
