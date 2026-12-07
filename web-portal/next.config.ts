import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // `next dev` otherwise writes a generated web-portal/AGENTS.md that competes with the repo's
  // sovereign charter at ../AGENTS.md.
  agentRules: false,
  output: "standalone",
  poweredByHeader: false,
  reactStrictMode: true,
  images: {
    unoptimized: true,
  },
};

export default nextConfig;
