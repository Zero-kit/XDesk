import { tr } from "../i18n";
import { isVersion } from "../lib/semver";

// The catalog contains headings, plain paragraphs, bold leads and bullet lists. Keep
// everything else as inert text, including any HTML in the release body.
export function ReleaseSummary({ notes, className = "" }: { notes?: string; className?: string }) {
  if (typeof notes !== "string") return null;
  const blocks: (string | string[] | { heading: string })[] = [];
  for (const line of notes.split("\n").map(line => line.trim())) {
    if (!line || (line.startsWith("Verified-From: ") && isVersion(line.slice("Verified-From: ".length)))) continue;
    const heading = line.match(/^#{1,6}\s+(.+)$/);
    if (heading) {
      blocks.push({ heading: heading[1] });
    } else if (/^[-*] /.test(line)) {
      const previous = blocks.at(-1);
      if (Array.isArray(previous)) previous.push(line.slice(2));
      else blocks.push([line.slice(2)]);
    } else {
      blocks.push(line);
    }
  }
  if (!blocks.length) return null;
  return (
    <section className={`select-text space-y-2 text-[13px] leading-5 text-secondary-foreground [overflow-wrap:anywhere] ${className}`}>
      {(typeof blocks[0] === "string" || Array.isArray(blocks[0])) && (
        <h3 className="font-semibold text-card-foreground">{tr("updateHighlights")}</h3>
      )}
      {blocks.map((block, index) => {
        if (Array.isArray(block)) return (
          <ul key={index} className="list-disc space-y-1.5 pl-4 marker:text-muted-foreground">
            {block.map((item, i) => <li key={i} className="pl-0.5">{item}</li>)}
          </ul>
        );
        if (typeof block !== "string") {
          return <h3 key={index} className="font-semibold text-card-foreground">{block.heading}</h3>;
        }
        const lead = block.match(/^\*\*(.+?)\*\*\s*(.*)$/);
        return (
          <p key={index}>
            {lead ? <><strong className="block font-semibold text-card-foreground">{lead[1]}</strong>{lead[2]}</> : block}
          </p>
        );
      })}
    </section>
  );
}
