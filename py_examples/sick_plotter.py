#!/usr/bin/python3

import socket
import sys
import numpy as np
import matplotlib.pyplot as plt
import matplotlib.animation as animation

# --- CONFIGURATION ---
LMS_IP = "192.168.24.14"      # Change to your LMS111 IP address
LMS_PORT = 2111             # Default CoLa-A ASCII port
MAX_RANGE_METERS = 20.0     # LMS111 maximum standard operational range

# CoLa-A frames open with STX (0x02) and close with ETX (0x03)
START_STREAM = b"\x02sEN LMDscandata 1\x03"
STOP_STREAM = b"\x02sEN LMDscandata 0\x03"

class LMS111Visualizer:
    def __init__(self, ip, port):
        self.ip = ip
        self.port = port
        self.sock = None
        self.buffer = ""
        
        # Connect immediately
        self.connect_lidar()
        
        # Setup Plotting Window
        self.fig, self.ax = plt.subplots(subplot_kw={'projection': 'polar'})
        self.fig.canvas.manager.set_window_title(f"SICK LMS111 Live Scan ({self.ip})")
        
        # SICK LMS111 scans 270 degrees (from -45° to +225°)
        self.ax.set_theta_zero_location('N') # 'N' makes 0 degrees point forward
        self.ax.set_theta_direction(-1)      # Clockwise rotation matching sensor frame
        self.ax.set_ylim(0, MAX_RANGE_METERS)
        self.ax.grid(True)
        
        # Initialize line object for points (red dots)
        self.line, = self.ax.plot([], [], 'ro', markersize=2)
        
    def connect_lidar(self):
        try:
            self.sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            self.sock.settimeout(2.0)
            self.sock.connect((self.ip, self.port))
            self.sock.sendall(START_STREAM)
            print(f"[*] Successfully streaming from LMS111 at {self.ip}:{self.port}")
        except Exception as e:
            print(f"[-] Connection Error: {e}")
            sys.exit(1)

    def parse_telegram(self, telegram_str):
        """Parses the raw ASCII telegram to extract point ranges."""
        tokens = telegram_str.split()
        if "DIST1" not in tokens:
            return None
            
        # Find where distance payload starts
        # Pattern format typically: ... DIST1 [Scale Factor] [Offset] [Num Points] [Hex Data...]
        dist_idx = tokens.index("DIST1")
        scale_factor_hex = tokens[dist_idx + 1]
        num_points = int(tokens[dist_idx + 5], 16)
            
        # Extract hexadecimal values
        start_data_idx = dist_idx + 6
        hex_data = tokens[start_data_idx : start_data_idx + num_points]
            
        # Map hex to millimeters, then divide to scale to meters
        scale = 1.0 if scale_factor_hex == "3F800000" else 2.0  # Common SICK float factors
        ranges = [int(h, 16) / 1000.0 for h in hex_data]
            
        return ranges

    def update_plot(self, frame):
        """Core animation loop runner."""
        try:
            # Receive data chunk from TCP socket buffer
            packet = self.sock.recv(16384).decode('ascii', errors='ignore')
            self.buffer += packet
            
            # Delimit frames by ETX token (0x03)
            if "\x03" in self.buffer:
                frames = self.buffer.split("\x03")
                # Handle the complete last frame
                latest_frame = frames[-2]
                self.buffer = frames[-1] # Put remainder back into buffer
                
                ranges = self.parse_telegram(latest_frame)
                if ranges:
                    # Construct matching angular layout array over the 270 deg aperture
                    # Start angle: -45 deg (-pi/4 rad), Stop angle: +225 deg (5*pi/4 rad)
                    angles = np.linspace(-np.pi/4, 5*np.pi/4, len(ranges))
                    
                    # Filter out noise readings (0m or out of limits errors)
                    valid_idx = (np.array(ranges) > 0.05) & (np.array(ranges) <= MAX_RANGE_METERS)
                    
                    # Update plot geometry elements
                    self.line.set_data(angles[valid_idx], np.array(ranges)[valid_idx])
                    
        except socket.timeout:
            pass # Keep alive loop spinning smoothly
        except Exception as e:
            print(f"[-] Frame drop or read lag: {e}")
            
        return self.line,

    def run(self):
        # Fire up Matplotlib FuncAnimation wrapper loops
        ani = animation.FuncAnimation(self.fig, self.update_plot, blit=True, interval=30)
        try:
            plt.show()
        finally:
            # Gracefully tell the LiDAR to stop hammering your network interface when closing window
            print("\n[*] Shutting down. Stopping data stream stream...")
            self.sock.sendall(STOP_STREAM)
            self.sock.close()

if __name__ == "__main__":
    visualizer = LMS111Visualizer(LMS_IP, LMS_PORT)
    visualizer.run()
