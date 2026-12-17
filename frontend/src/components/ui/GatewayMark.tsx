export function GatewayMark({
  className = "h-[34px] w-[34px]",
  iconClassName = "h-4 w-4",
}: {
  className?: string;
  iconClassName?: string;
}) {
  return (
    <div
      className={`${className} rounded-[9px] bg-gradient-to-b from-[#1e1f25] to-[#111114] dark:from-[#f3f4f6] dark:to-[#d4d7df] text-white dark:text-[#0f1013] shadow-[0_2px_5px_rgba(17,17,20,0.22),inset_0_1px_0_rgba(255,255,255,0.16)] dark:shadow-[0_2px_6px_rgba(0,0,0,0.4),inset_0_1px_0_rgba(255,255,255,0.7)] flex items-center justify-center shrink-0`}
    >
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="2.1"
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
        className={iconClassName}
      >
        <path d="M5 7h8l4 5-4 5H5" />
        <path d="M19 7v10" />
      </svg>
    </div>
  );
}
