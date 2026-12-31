// The wall behind the tracks: thin white drawings of car parts, in the dark theme only. It is only a picture, and
// its lines are faint, so that the text on it stays easy to read. The parent needs `relative`.
export function Blueprint() {
  const spokes = [0, 45, 90, 135]
  return (
    <svg
      viewBox="0 0 900 640" preserveAspectRatio="xMidYMid slice" fill="none" aria-hidden data-blueprint
      className="pointer-events-none absolute inset-0 hidden h-full w-full stroke-white/8 dark:block"
    >
      <defs>
        <pattern id="blueprint-grid" width="30" height="30" patternUnits="userSpaceOnUse">
          <path d="M30 0H0V30" className="stroke-white/3" />
        </pattern>
      </defs>
      <rect width="900" height="640" fill="url(#blueprint-grid)" stroke="none" />

      {/* A wheel and a brake disc, with their centre lines. */}
      {[[95, 130, 78], [770, 540, 92]].map(([x, y, r]) => (
        <g key={x} transform={`translate(${x} ${y})`}>
          {[1, 0.86, 0.42, 0.16].map(share => <circle key={share} r={r * share} />)}
          {spokes.map(turn => <path key={turn} d={`M${-r * 0.86} -4H${-r * 0.42}M${-r * 0.86} 4H${-r * 0.42}M${r * 0.42} -4H${r * 0.86}M${r * 0.42} 4H${r * 0.86}`} transform={`rotate(${turn})`} />)}
          <path d={`M${-r * 1.2} 0H${r * 1.2}M0 ${-r * 1.2}V${r * 1.2}`} strokeDasharray="12 4 2 4" />
        </g>
      ))}

      {/* A car from the side, with its measures. */}
      <g transform="translate(250 215)">
        <path d="M0 95Q0 62 28 58L105 50Q150 8 200 5H262Q310 8 348 48L420 58Q446 66 446 95L440 108H392A40 40 0 0 0 312 108H128A40 40 0 0 0 48 108H6Z" />
        <path d="M122 50Q158 18 200 15H222V50ZM232 15H260Q296 18 326 50H232ZM227 50V104M28 70H60M400 70H440" />
        <circle cx="88" cy="108" r="33" /><circle cx="88" cy="108" r="21" />
        <circle cx="352" cy="108" r="33" /><circle cx="352" cy="108" r="21" />
        <path d="M-20 141H470" />
        <path d="M88 150V178M352 150V178M88 170H352M96 166L88 170L96 174M344 166L352 170L344 174" />
        <path d="M488 5V141M484 13L488 5L492 13M484 133L488 141L492 133M270 5H496" />
      </g>

      {/* An engine from the front. */}
      <g transform="translate(610 40)">
        <path d="M60 130L10 50L50 25L100 100L150 25L190 50L140 130V165H60Z" />
        <path d="M22 70L62 45M34 88L74 62M178 70L138 45M166 88L126 62M78 20H122V60L100 88L78 60Z" />
        <circle cx="100" cy="135" r="22" /><circle cx="100" cy="135" r="8" />
      </g>

      {/* A gear train, and tables of notes. */}
      <g transform="translate(110 500)">
        <circle r="58" strokeDasharray="7 5" strokeWidth="6" /><circle r="48" /><circle r="14" />
        <circle cx="92" cy="-32" r="34" strokeDasharray="6 4" strokeWidth="5" /><circle cx="92" cy="-32" r="26" /><circle cx="92" cy="-32" r="8" />
      </g>
      {[[255, 40, 150], [440, 50, 110], [300, 470, 130], [480, 500, 150]].map(([x, y, width]) => (
        <g key={x} transform={`translate(${x} ${y})`}>
          <rect width={width} height="84" />
          <path d={`M0 16H${width}M${width * 0.35} 16V84`} />
          <path d={`M8 30H${width - 12}M8 42H${width - 30}M8 54H${width - 18}M8 66H${width - 40}`} strokeDasharray="14 4 6 3 22 5" />
        </g>
      ))}
    </svg>
  )
}
