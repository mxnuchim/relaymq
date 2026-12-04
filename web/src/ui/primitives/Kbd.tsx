export function Kbd({ children }: { children: string }) {
  return (
    <kbd
      style={{
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        minWidth: 18,
        height: 18,
        padding: "0 5px",
        borderRadius: 4,
        border: "1px solid var(--border-strong)",
        background: "var(--surface-2)",
        color: "var(--text-muted)",
        fontSize: 11,
        lineHeight: 1,
      }}
    >
      {children}
    </kbd>
  );
}
