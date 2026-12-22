import { useId } from "react";
import type { Theme } from "~/lib/client/infrastructure/api/appearance";
import styles from "./ThemePattern.module.css";

function Motif({ theme }: { theme: Theme }) {
  switch (theme) {
    case "mono":
      return Array.from({ length: 16 }, (_, i) => (
        <rect key={i} x="-142" y="-142" width="284" height="284" rx="40"
          transform={`translate(${i * 5 - 38} ${i * -4 + 30}) rotate(${i * 3 - 14})`} />
      ));
    case "night":
      return <>
        {[65, 95, 128, 165, 206].map(r => <circle key={r} r={r} />)}
        <g fill="currentColor" stroke="none">
          <circle cx="95" r="5" /><circle cy="-165" r="8" /><circle cx="103" cy="178.4" r="4" />
          <path d="M0-26Q2-2 22 0Q2 2 0 26Q-2 2-22 0Q-2-2 0-26" />
        </g>
      </>;
    case "dawn":
      return Array.from({ length: 12 }, (_, i) => {
        const r = 38 + i * 15;
        return <path key={r} d={`M-${r} 44a${r} ${r} 0 0 1 ${2 * r} 0M-${r} ${180 - i * 11}h${2 * r}`} />;
      });
    case "harbor":
      return Array.from({ length: 18 }, (_, i) => (
        <path key={i} d="M-290 24C-70-310 70 310 290-24" transform={`rotate(${i * 2 - 22}) translate(0 ${i * 9 - 77})`} />
      ));
    case "sakura":
      return Array.from({ length: 12 }, (_, i) => (
        <ellipse key={i} rx="62" ry="108" cy="-96" transform={`rotate(${i * 30})`} />
      ));
  }
}

// Reuse one small drawing at opposite edges, leaving the center clear for controls.
export function ThemePattern({ theme }: { theme: Theme }) {
  const id = useId();
  return (
    <svg aria-hidden="true" focusable="false" data-pattern={theme} className={styles.pattern}
      fill="none" stroke="currentColor">
      <symbol id={id} viewBox="-240 -240 480 480" overflow="visible">
        <g strokeWidth="1"><Motif theme={theme} /></g>
      </symbol>
      <use href={`#${id}`} width="40%" height="62%" x="-12%" y="32%" />
      <use href={`#${id}`} width="40%" height="62%" x="-12%" y="32%" className={styles.opposite} />
    </svg>
  );
}
