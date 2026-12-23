import React, { useEffect } from "react";
import { useNavigate } from "react-router-dom";
export const RouterNavigateBridge: React.FC<{
  navRef: React.MutableRefObject<((path: string, opts?: { state?: unknown }) => void) | null>;
}> = ({ navRef }) => {
  const navigate = useNavigate();
  useEffect(() => {
    navRef.current = navigate;
  }, [navigate, navRef]);
  return null;
};
