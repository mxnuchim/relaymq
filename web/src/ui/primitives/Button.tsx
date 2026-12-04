import { forwardRef, type ButtonHTMLAttributes } from "react";
import s from "./Button.module.css";

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: "sm" | "md";
  /** A square button holding only an icon; it must have an aria-label. */
  iconOnly?: boolean;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { variant = "secondary", size = "md", iconOnly, className, type = "button", ...rest },
  ref,
) {
  const cls = [s.btn, s[variant], size === "sm" ? s.sm : "", iconOnly ? s.icon : "", rest["aria-pressed"] === true ? s.pressed : "", className ?? ""]
    .filter(Boolean)
    .join(" ");
  return <button ref={ref} type={type} className={cls} {...rest} />;
});
