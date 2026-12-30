interface LedgerMarkProps {
  size?: number;
}

export default function LedgerMark({ size = 24 }: LedgerMarkProps) {
  return (
    <svg
      className="rail-mark"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="4" y="3.5" width="16" height="17" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
      <path d="M8.5 3.5v17" stroke="currentColor" strokeWidth="1.5" />
      <path
        d="M11.5 8.5h5.5M11.5 12h5.5M11.5 15.5h3.5"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="square"
      />
    </svg>
  );
}
