#!/usr/bin/python3
import socket

# Define your SICK LMS111 IP configuration
LMS_IP = "192.168.24.14"
LMS_PORT = 2111         # Default CoLa-A (ASCII) port

# CoLa-A telegrams open with STX (0x02) and close with ETX (0x03)
START_STREAM = b"\x02sEN LMDscandata 1\x03"

def stream_raw_data():
    # Connect to the LiDAR via TCP/IP
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.connect((LMS_IP, LMS_PORT))
        print(f"Connected to LMS111 at {LMS_IP}:{LMS_PORT}")
        
        # Send command to start continuous measurement data stream
        s.sendall(START_STREAM)

        buff = b''
        while True:
            block = s.recv(4096)
            if not block:
                break
            buff += block

            while (end := buff.find(b'\x03')) != -1:
                data = buff[:end]
                buff = buff[end + 1:]
                              
                # Print the raw text frame payload
                # In standard ASCII CoLa, distance data is formatted as space-separated hex values
                print(data.decode('ascii', errors='ignore'))
                
if __name__ == "__main__":
    stream_raw_data()
