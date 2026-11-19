export const eventChannels = ["Application", "System", "Security"] as const;
export type EventChannel = (typeof eventChannels)[number];

export function logStartRequest(options: {
  eventSnapshot: boolean;
  eventChannel: EventChannel;
  source: "journal" | "file";
  service: string;
  path: string;
  lines: number;
  follow: boolean;
}) {
  const { eventSnapshot, eventChannel, source, service, path, lines, follow } = options;
  return {
    op: "start",
    source: eventSnapshot ? "eventlog" : source,
    service: eventSnapshot ? eventChannel : source === "journal" ? service.trim() : "",
    path: !eventSnapshot && source === "file" ? path.trim() : "",
    lines,
    follow: eventSnapshot ? false : follow,
  };
}
