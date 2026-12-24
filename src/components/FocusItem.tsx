import { Focusable } from "@decky/ui";
import React, { useState } from "react";

interface FocusItemProps {
  onActivate?: () => void;
  onFocus?: (e: React.FocusEvent<HTMLDivElement>) => void;
  style?: React.CSSProperties;
  focusedStyle?: React.CSSProperties;
  scrollIntoViewOnFocus?: boolean;
  children: React.ReactNode;
}

export const FocusItem: React.FC<FocusItemProps> = ({
  onActivate,
  onFocus,
  style,
  focusedStyle,
  scrollIntoViewOnFocus,
  children,
}) => {
  const [focused, setFocused] = useState(false);

  return (
    <Focusable
      onActivate={onActivate}
      onClick={onActivate}
      onFocus={(e: React.FocusEvent<HTMLDivElement>) => {
        setFocused(true);
        onFocus?.(e);
        if (scrollIntoViewOnFocus) {
          e.currentTarget.scrollIntoView({ block: "nearest" });
        }
      }}
      onBlur={() => setFocused(false)}
      style={{
        ...style,
        ...(focused
          ? {
              outline: "2px solid #ffffff",
              outlineOffset: "1px",
              boxShadow: "0 0 0 2px rgba(0,112,209,0.55)",
              ...(focusedStyle ?? {}),
            }
          : {}),
      }}
    >
      {children}
    </Focusable>
  );
};
