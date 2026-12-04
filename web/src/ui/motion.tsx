// Motion, loaded lazily. LazyMotion keeps the animation engine out of the
// first paint; `strict` makes it an error to use the heavy `motion.*`
// components instead of the light `m.*` ones.
//
// reducedMotion="user": when the OS asks for reduced motion, Motion drops
// transform and layout animation but keeps opacity, so state changes become
// short cross-fades instead of disappearing (INTERFACE D-012).
import { LazyMotion, MotionConfig } from "motion/react";
import type { ReactNode } from "react";
import { ease, duration } from "../tokens/tokens";

const loadFeatures = () => import("./motionFeatures").then((m) => m.default);

export function MotionProvider({ children }: { children: ReactNode }) {
  return (
    <LazyMotion features={loadFeatures} strict>
      <MotionConfig reducedMotion="user" transition={{ duration: duration.medium / 1000, ease: [...ease.standard] }}>
        {children}
      </MotionConfig>
    </LazyMotion>
  );
}

/** Seconds, for Motion, from a duration token in ms. */
export const sec = (ms: number) => ms / 1000;
export const bezier = (b: readonly number[]) => [...b] as [number, number, number, number];
